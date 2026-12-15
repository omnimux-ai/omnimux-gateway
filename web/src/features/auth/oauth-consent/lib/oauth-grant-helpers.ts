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
import { toIntlLocale } from '@/i18n/languages'

export const DEFAULT_QUOTA_PER_CREDIT = 50_000

export interface OAuthScopeMeta {
  scope: string
  labelKey: string
  descriptionKey: string
  highPrivilege: boolean
}

const OAUTH_SCOPE_CATALOG: Record<string, Omit<OAuthScopeMeta, 'scope'>> = {
  'profile:read': {
    labelKey: 'Profile',
    descriptionKey: 'View your account profile and plan tier',
    highPrivilege: false,
  },
  'wallet:read': {
    labelKey: 'Wallet balance',
    descriptionKey: 'View your credit balance and billing status',
    highPrivilege: false,
  },
  'usage:read': {
    labelKey: 'Usage logs',
    descriptionKey: 'Read your API usage and spend history',
    highPrivilege: false,
  },
  'files:read': {
    labelKey: 'Read files',
    descriptionKey: 'Download uploaded media assets and task outputs',
    highPrivilege: false,
  },
  'files:write': {
    labelKey: 'Upload files',
    descriptionKey: 'Upload media inputs and temporary workspace assets',
    highPrivilege: false,
  },
  'research:read': {
    labelKey: 'Creator research',
    descriptionKey: 'Read creator analytics, rankings, and transcripts',
    highPrivilege: false,
  },
  'influencer:read': {
    labelKey: 'AI Influencer library',
    descriptionKey: 'List your saved digital characters and studio assets',
    highPrivilege: false,
  },
  'influencer_creation:read': {
    labelKey: 'Creation tasks',
    descriptionKey: 'Inspect video, image, and character generation tasks',
    highPrivilege: false,
  },
  'influencer_creation:write': {
    labelKey: 'Create media tasks',
    descriptionKey: 'Start digital character styling, video, or upscale tasks',
    highPrivilege: false,
  },
  'inspiration:read': {
    labelKey: 'Inspiration gallery',
    descriptionKey: 'Browse and search public inspiration templates',
    highPrivilege: false,
  },
  'inspiration:write': {
    labelKey: 'Publish inspiration',
    descriptionKey: 'Save or share prompts and generation results',
    highPrivilege: false,
  },
  'social:read': {
    labelKey: 'Social accounts',
    descriptionKey: 'List your connected social publishing seats',
    highPrivilege: false,
  },
  'social:write': {
    labelKey: 'Social publishing',
    descriptionKey:
      'Create drafts and publish posts on connected social accounts',
    highPrivilege: true,
  },
  'model_relay:execute': {
    labelKey: 'Model relay',
    descriptionKey: 'Invoke AI models through the gateway using your credits',
    highPrivilege: true,
  },
}

export function getOAuthScopeMeta(scope: string): OAuthScopeMeta {
  const entry = OAUTH_SCOPE_CATALOG[scope]
  if (entry) {
    return { scope, ...entry }
  }
  return {
    scope,
    labelKey: scope,
    descriptionKey: '',
    highPrivilege: scope.endsWith(':write') || scope.endsWith(':execute'),
  }
}

export function getEffectiveQuotaPerCredit(quotaPerCredit?: number): number {
  if (
    typeof quotaPerCredit === 'number' &&
    Number.isFinite(quotaPerCredit) &&
    quotaPerCredit > 0
  ) {
    return quotaPerCredit
  }
  return DEFAULT_QUOTA_PER_CREDIT
}

export function quotaToCreditsInput(
  quota: number,
  quotaPerCredit?: number
): string {
  if (!Number.isFinite(quota) || quota <= 0) return '0'
  const perCredit = getEffectiveQuotaPerCredit(quotaPerCredit)
  const credits = quota / perCredit
  const rounded = Math.round(credits * 10000) / 10000
  return String(rounded)
}

export function creditsInputToQuota(
  raw: string,
  quotaPerCredit?: number
): number | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  const parsed = Number(trimmed)
  if (!Number.isFinite(parsed) || parsed < 0) return null
  const perCredit = getEffectiveQuotaPerCredit(quotaPerCredit)
  const quota = Math.round(parsed * perCredit)
  if (!Number.isSafeInteger(quota) || quota < 0) return null
  return quota
}

export type SpendCapValidationError =
  | 'invalid_number'
  | 'single_exceeds_zero_daily'
  | 'single_exceeds_daily'

export function validateQuotaSpendCaps(
  singleQuota: number | null,
  dailyQuota: number | null
): SpendCapValidationError | null {
  if (singleQuota === null || dailyQuota === null) {
    return 'invalid_number'
  }
  if (singleQuota < 0 || dailyQuota < 0) {
    return 'invalid_number'
  }
  if (dailyQuota === 0 && singleQuota > 0) {
    return 'single_exceeds_zero_daily'
  }
  if (dailyQuota > 0 && singleQuota > dailyQuota) {
    return 'single_exceeds_daily'
  }
  return null
}

export function formatCreditsCount(
  quota: number,
  quotaPerCredit: number | undefined,
  language: string
): string {
  const perCredit = getEffectiveQuotaPerCredit(quotaPerCredit)
  const value = Math.max(0, quota) / perCredit
  return new Intl.NumberFormat(toIntlLocale(language), {
    maximumFractionDigits: 2,
  }).format(value)
}
