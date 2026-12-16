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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  ExploreTemplateOption,
  PaginatedList,
  PatchResearchLinkPayload,
  RegressionBatchResult,
  ResearchEventsQuery,
  ResearchLinkAlertConfig,
  ResearchLinksQuery,
  ResearchTimeRangeDays,
  ResearchVideoImportEvent,
  ResearchVideoLink,
  ResearchVideoOverview,
} from './types'

type ApiEnvelope<T> = {
  success: boolean
  message?: string
  data: T
}

export async function getResearchOverview(
  days: ResearchTimeRangeDays
): Promise<ResearchVideoOverview> {
  const res = await api.get<ApiEnvelope<ResearchVideoOverview>>(
    '/api/research/admin/v1/overview',
    { params: { days } }
  )
  return requireServerSuccess(res.data).data
}

export async function listResearchLinks(
  params: ResearchLinksQuery
): Promise<PaginatedList<ResearchVideoLink>> {
  const res = await api.get<ApiEnvelope<PaginatedList<ResearchVideoLink>>>(
    '/api/research/admin/v1/links',
    { params }
  )
  return requireServerSuccess(res.data).data
}

export async function patchResearchLink(
  id: number,
  payload: PatchResearchLinkPayload
): Promise<ResearchVideoLink> {
  const res = await api.patch<ApiEnvelope<ResearchVideoLink>>(
    `/api/research/admin/v1/links/${id}`,
    payload
  )
  return requireServerSuccess(res.data).data
}

export async function listResearchEvents(
  params: ResearchEventsQuery
): Promise<PaginatedList<ResearchVideoImportEvent>> {
  const res = await api.get<ApiEnvelope<PaginatedList<ResearchVideoImportEvent>>>(
    '/api/research/admin/v1/events',
    { params }
  )
  return requireServerSuccess(res.data).data
}

export async function getExploreTemplates(
  surface: string
): Promise<ExploreTemplateOption[]> {
  const res = await api.get<
    ApiEnvelope<{ surface: string; items: ExploreTemplateOption[] }>
  >('/api/research/admin/v1/explore-templates', { params: { surface } })
  return requireServerSuccess(res.data).data?.items ?? []
}

export async function runResearchRegression(input: {
  mode: 'dry_run' | 'probe'
  confirm_probe?: boolean
  event_ids: number[]
}): Promise<RegressionBatchResult> {
  const res = await api.post<ApiEnvelope<RegressionBatchResult>>(
    '/api/research/admin/v1/regression',
    input
  )
  return requireServerSuccess(res.data).data
}

export async function getResearchAlertConfig(): Promise<ResearchLinkAlertConfig> {
  const res = await api.get<ApiEnvelope<ResearchLinkAlertConfig>>(
    '/api/research/admin/v1/alert-config'
  )
  return requireServerSuccess(res.data).data
}

export async function updateResearchAlertConfig(
  payload: ResearchLinkAlertConfig
): Promise<ResearchLinkAlertConfig> {
  const res = await api.put<ApiEnvelope<ResearchLinkAlertConfig>>(
    '/api/research/admin/v1/alert-config',
    payload
  )
  return requireServerSuccess(res.data).data
}
