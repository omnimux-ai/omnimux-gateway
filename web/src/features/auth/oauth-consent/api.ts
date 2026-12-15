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
import { isAxiosError } from 'axios'

import { api } from '@/lib/api'
import { sanitizeExternalHttpUrl } from '@/lib/safe-url'
import { authRequestOptions } from '@/lib/secure-verification'

export interface OAuthEligibleApiToken {
  id: number
  name: string
  group: string
  remain_quota: number
  unlimited_quota: boolean
}

export interface OAuthConsentView {
  client_id: string
  client_name: string
  redirect_host: string
  resource: string
  requested_scopes: string[]
  allowed_scopes: string[]
  default_single_quota: number
  default_daily_quota: number
  quota_per_credit: number
  eligible_api_tokens: OAuthEligibleApiToken[]
  expires_at: number
}

export interface OAuthConsentDecisionRequest {
  decision: 'approve' | 'deny'
  scopes?: string[]
  max_single_quota?: number
  max_daily_quota?: number
  bound_api_token_id?: number
}

export interface OAuthConsentDecisionResponse {
  redirect_url: string
}

interface ConsentApiEnvelope<T> {
  success?: boolean
  code?: string
  message?: string
  data?: T
}

export class OAuthConsentApiError extends Error {
  readonly code?: string
  readonly status?: number

  constructor(message: string, code?: string, status?: number) {
    super(message)
    this.name = 'OAuthConsentApiError'
    this.code = code
    this.status = status
  }
}

function toConsentApiError(
  error: unknown,
  fallback: string
): OAuthConsentApiError {
  if (error instanceof OAuthConsentApiError) return error
  if (isAxiosError<ConsentApiEnvelope<unknown>>(error)) {
    const status = error.response?.status
    const body = error.response?.data
    const message =
      typeof body?.message === 'string' && body.message.trim()
        ? body.message.trim()
        : fallback
    const code = typeof body?.code === 'string' ? body.code.trim() : undefined
    return new OAuthConsentApiError(message, code, status)
  }
  if (error instanceof Error && error.message.trim()) {
    return new OAuthConsentApiError(error.message.trim())
  }
  return new OAuthConsentApiError(fallback)
}

export async function getOAuthConsentView(
  flow: string,
  signal?: AbortSignal
): Promise<OAuthConsentView> {
  try {
    const response = await api.get<ConsentApiEnvelope<OAuthConsentView>>(
      `/api/oauth2/consent/${encodeURIComponent(flow)}`,
      {
        ...authRequestOptions,
        signal,
      }
    )
    const body = response.data
    if (!body?.success || !body.data) {
      throw new OAuthConsentApiError(
        body?.message || 'Failed to load authorization request',
        body?.code
      )
    }
    return body.data
  } catch (error) {
    throw toConsentApiError(error, 'Failed to load authorization request')
  }
}

export async function submitOAuthConsentDecision(
  flow: string,
  payload: OAuthConsentDecisionRequest,
  signal?: AbortSignal
): Promise<OAuthConsentDecisionResponse> {
  try {
    const response = await api.post<
      ConsentApiEnvelope<OAuthConsentDecisionResponse>
    >(`/api/oauth2/consent/${encodeURIComponent(flow)}`, payload, {
      ...authRequestOptions,
      signal,
    })
    const body = response.data
    if (!body?.success || !body.data?.redirect_url) {
      throw new OAuthConsentApiError(
        body?.message || 'Failed to complete authorization',
        body?.code
      )
    }
    const safeRedirectUrl = sanitizeExternalHttpUrl(body.data.redirect_url)
    if (!safeRedirectUrl) {
      throw new OAuthConsentApiError(
        'Unsafe OAuth redirect target returned by server',
        'OAUTH_REDIRECT_UNSAFE',
        400
      )
    }
    return { redirect_url: safeRedirectUrl }
  } catch (error) {
    throw toConsentApiError(error, 'Failed to complete authorization')
  }
}
