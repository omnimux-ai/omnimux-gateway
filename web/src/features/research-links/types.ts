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
export type ResearchOpsStatus = 'new' | 'reviewing' | 'adopted' | 'ignored'

export type ResearchEntryPoint =
  | 'gateway_research'
  | 'client_rejected'
  | 'direct_imported'
  | 'share_extension'

export type ResearchEventStatus = 'succeeded' | 'failed'

export type ResearchTimeRangeDays = '1' | '7' | '30'

export type ResearchLinkSort =
  | 'unique_users'
  | 'total_imports'
  | 'remake_count'
  | 'failures'
  | 'recent'

export interface ResearchPlatformStat {
  platform: string
  total_imports: number
  success_count: number
  failure_count: number
  success_rate: number
}

export interface ResearchErrorStat {
  error_code: string
  count: number
}

export interface ResearchLinkAlertConfig {
  enabled: boolean
  threshold_pct: number
  min_samples: number
  cooldown_min: number
  window_min: number
}

export interface ResearchLinkActiveAlert {
  platform: string
  total_samples: number
  success_rate: number
  threshold_pct: number
}

export interface ResearchVideoOverview {
  total_imports: number
  success_count: number
  failure_count: number
  success_rate: number
  unique_links: number
  unique_users: number
  remake_converts: number
  platform_stats: ResearchPlatformStat[]
  error_stats: ResearchErrorStat[]
  alert_config: ResearchLinkAlertConfig
  active_alerts: ResearchLinkActiveAlert[]
}

export interface ResearchVideoLink {
  id: number
  canonical_key: string
  platform: string
  video_id: string
  canonical_url: string
  title: string
  author_handle: string
  author_name: string
  duration_sec: number
  total_imports: number
  success_count: number
  failure_count: number
  unique_user_count: number
  remake_convert_count: number
  last_status: ResearchEventStatus | string
  last_error_code: string
  first_seen_at: number
  last_seen_at: number
  ops_status: ResearchOpsStatus
  ops_note: string
  linked_explore_surface: string
  linked_explore_id: string
  updated_at: number
}

export interface ResearchVideoImportEvent {
  id: number
  import_id: string
  user_id: number
  entry_point: ResearchEntryPoint | string
  platform: string
  canonical_key: string
  video_id: string
  canonical_url: string
  raw_host: string
  status: ResearchEventStatus | string
  error_code: string
  error_message: string
  http_status: number
  latency_ms: number
  title: string
  author_handle: string
  duration_sec: number
  requested_quality: string
  selected_quality: string
  cost_usd: number
  request_id: string
  linked_task_id: string
  client_surface: string
  app_version: string
  created_at: number
}

export interface PaginatedList<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export interface ExploreTemplateOption {
  id: string
  title: string
  category?: string
  mode?: string
}

export interface RegressionResultItem {
  event_id: number
  platform: string
  canonical_url: string
  prev_error_code: string
  passed: boolean
  error_code?: string
  message: string
  latency_ms: number
}

export interface RegressionBatchResult {
  mode: 'dry_run' | 'probe'
  total: number
  passed: number
  failed: number
  items: RegressionResultItem[]
}

export interface ResearchLinksQuery {
  days: ResearchTimeRangeDays
  platform: string
  ops_status: string
  sort: ResearchLinkSort
  q: string
  page: number
  page_size: number
}

export interface ResearchEventsQuery {
  days: ResearchTimeRangeDays
  platform: string
  status: string
  error_code: string
  entry_point: string
  link_id?: number
  q: string
  page: number
  page_size: number
}

export interface PatchResearchLinkPayload {
  ops_status?: ResearchOpsStatus
  ops_note?: string
  linked_explore_surface?: string
  linked_explore_id?: string
}
