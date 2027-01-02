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
import { hasControlCharacters } from '@/lib/safe-url'
import type { AuthUser } from '@/stores/auth-store'

// fork: since the desktop landing became the omnimux.ai homepage (2026-10-27),
// a sign-in with no explicit destination returns to `/`. An explicit internal
// `?redirect=` still wins, and its same-origin validation is unchanged.
export const DEFAULT_AUTH_REDIRECT = '/'

export function defaultAuthRedirect(): string {
  return DEFAULT_AUTH_REDIRECT
}

export function resolveAuthRedirect(value: unknown, origin: string): string {
  return sanitizeAuthRedirect(value, origin) ?? defaultAuthRedirect()
}

export function isCliLoginRedirect(redirect?: string): boolean {
  if (!redirect) return false
  return redirect === '/cli/login' || redirect.startsWith('/cli/login?')
}

export function isOAuthConsentRedirect(redirect?: string): boolean {
  if (!redirect) return false
  return redirect === '/oauth/consent' || redirect.startsWith('/oauth/consent?')
}

const authRoutePrefixes = [
  '/sign-in',
  '/sign-up',
  '/register',
  '/otp',
  '/forgot-password',
  '/reset-password',
  '/reset',
  '/user/reset',
] as const

function normalizeRedirectPathname(rawPath: string): string {
  const withoutQueryOrHash = rawPath.split(/[?#]/, 1)[0] ?? ''
  let decoded = withoutQueryOrHash
  try {
    decoded = decodeURIComponent(withoutQueryOrHash)
  } catch {
    decoded = withoutQueryOrHash
  }
  const normalized = decoded.toLowerCase().replaceAll(/\/{2,}/g, '/')
  if (normalized.length > 1 && normalized.endsWith('/')) {
    return normalized.replaceAll(/\/+$/g, '') || '/'
  }
  return normalized
}

export function isAuthRoutePath(path: string): boolean {
  const pathname = normalizeRedirectPathname(path)
  if (
    authRoutePrefixes.some(
      (prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`)
    )
  ) {
    return true
  }
  // Exclude OAuth callback routes (/oauth, /oauth/<provider>) while keeping /oauth/consent redirectable.
  if (pathname === '/oauth') {
    return true
  }
  if (pathname.startsWith('/oauth/')) {
    return (
      pathname !== '/oauth/consent' && !pathname.startsWith('/oauth/consent/')
    )
  }
  return false
}

export function buildSignInRedirectDestination(
  currentHref: string,
  origin: string
): string | undefined {
  const sanitized = sanitizeAuthRedirect(currentHref, origin)
  if (!sanitized || sanitized === '/' || isAuthRoutePath(sanitized)) {
    return undefined
  }
  return sanitized
}

export function buildSignInRedirectHref(
  currentHref: string,
  origin: string
): string {
  const destination = buildSignInRedirectDestination(currentHref, origin)
  if (!destination) return '/sign-in'
  return `/sign-in?redirect=${encodeURIComponent(destination)}`
}

const allowedRedirectProtocols = new Set(['http:', 'https:'])

export function getSavedLanguage(user: AuthUser): string | undefined {
  if (typeof user.language === 'string') {
    return user.language
  }

  if (user.setting && typeof user.setting === 'object') {
    return typeof user.setting.language === 'string'
      ? user.setting.language
      : undefined
  }

  if (typeof user.setting !== 'string') {
    return undefined
  }

  try {
    const setting = JSON.parse(user.setting) as { language?: unknown }
    return typeof setting.language === 'string' ? setting.language : undefined
  } catch {
    return undefined
  }
}

export function sanitizeAuthRedirect(
  value: unknown,
  origin: string
): string | null {
  if (typeof value !== 'string') return null

  const target = value.trim()
  if (
    !target ||
    hasControlCharacters(target) ||
    target.includes('\\') ||
    target.startsWith('//')
  ) {
    return null
  }

  let trustedOrigin: URL
  try {
    trustedOrigin = new URL(origin)
  } catch {
    return null
  }
  if (!allowedRedirectProtocols.has(trustedOrigin.protocol)) return null

  let redirectURL: URL
  try {
    redirectURL = target.startsWith('/')
      ? new URL(target, trustedOrigin.origin)
      : new URL(target)
  } catch {
    return null
  }

  if (
    !allowedRedirectProtocols.has(redirectURL.protocol) ||
    redirectURL.origin !== trustedOrigin.origin ||
    !redirectURL.pathname.startsWith('/') ||
    redirectURL.pathname.startsWith('//')
  ) {
    return null
  }

  return `${redirectURL.pathname}${redirectURL.search}${redirectURL.hash}`
}
