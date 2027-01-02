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
import { describe, expect, test } from 'vitest'

import type { AuthUser } from '@/stores/auth-store'

import {
  buildSignInRedirectDestination,
  buildSignInRedirectHref,
  getSavedLanguage,
  isAuthRoutePath,
  sanitizeAuthRedirect,
} from './auth-redirect'

const origin = 'https://dashboard.example.com'

describe('authentication redirect validation', () => {
  test('preserves safe internal paths, search parameters, and fragments', () => {
    expect(sanitizeAuthRedirect('/console?tab=usage#recent', origin)).toBe(
      '/console?tab=usage#recent'
    )
    expect(
      sanitizeAuthRedirect(
        'https://dashboard.example.com/dashboard?tab=quota#daily',
        origin
      )
    ).toBe('/dashboard?tab=quota#daily')
  })

  test('rejects external and ambiguously parsed redirect targets', () => {
    const unsafeTargets: unknown[] = [
      undefined,
      '',
      'dashboard',
      '//attacker.example/path',
      'https://attacker.example/path',
      'https://dashboard.example.com//attacker.example/path',
      'https://dashboard.example.com/\t/attacker.example/path',
      '/console\r\nLocation: https://attacker.example',
      '/\u0000/dashboard',
      'javascript:alert(1)',
      '/\\attacker.example/path',
      'https:\\attacker.example/path',
    ]

    for (const target of unsafeTargets) {
      expect(sanitizeAuthRedirect(target, origin)).toBe(null)
    }
  })

  test('rejects invalid or non-HTTP application origins', () => {
    expect(sanitizeAuthRedirect('/dashboard', 'not-an-origin')).toBe(null)
    expect(sanitizeAuthRedirect('/dashboard', 'file:///tmp/app')).toBe(null)
  })

  test('detects auth route paths without blocking non-auth siblings', () => {
    expect(isAuthRoutePath('/sign-in')).toBe(true)
    expect(isAuthRoutePath('/SIGN-IN')).toBe(true)
    expect(isAuthRoutePath('/sign-in/')).toBe(true)
    expect(isAuthRoutePath('/%73ign-in')).toBe(true)
    expect(isAuthRoutePath('/sign-in?redirect=%2Fcli%2Flogin')).toBe(true)
    expect(isAuthRoutePath('/sign-up/step-2')).toBe(true)
    expect(isAuthRoutePath('/register')).toBe(true)
    expect(isAuthRoutePath('/otp#verify')).toBe(true)
    expect(isAuthRoutePath('/forgot-password')).toBe(true)
    expect(isAuthRoutePath('/reset-password/token')).toBe(true)
    expect(isAuthRoutePath('/reset?email=a@b.com&token=secret')).toBe(true)
    expect(isAuthRoutePath('/user/reset?email=a@b.com&token=secret')).toBe(true)
    expect(isAuthRoutePath('/oauth?provider=wechat&code=1&state=2')).toBe(true)
    expect(isAuthRoutePath('/oauth/github?code=1&state=2')).toBe(true)
    expect(isAuthRoutePath('/oauth/consent?client_id=foo')).toBe(false)
    expect(isAuthRoutePath('/cli/login?user_code=ABCD-EFGH')).toBe(false)
    expect(isAuthRoutePath('/sign-in-help')).toBe(false)
  })

  test('builds sign-in redirect targets while dropping root, auth loops, callbacks, and external URLs', () => {
    expect(
      buildSignInRedirectDestination('/cli/login?user_code=ABCD-EFGH', origin)
    ).toBe('/cli/login?user_code=ABCD-EFGH')
    expect(
      buildSignInRedirectDestination('/oauth/consent?client_id=foo', origin)
    ).toBe('/oauth/consent?client_id=foo')
    expect(
      buildSignInRedirectHref('/cli/login?user_code=ABCD-EFGH', origin)
    ).toBe('/sign-in?redirect=%2Fcli%2Flogin%3Fuser_code%3DABCD-EFGH')
    expect(buildSignInRedirectDestination('/', origin)).toBe(undefined)
    expect(buildSignInRedirectHref('/', origin)).toBe('/sign-in')
    expect(
      buildSignInRedirectDestination('/sign-in?redirect=%2Fdashboard', origin)
    ).toBe(undefined)
    expect(
      buildSignInRedirectHref('/reset?email=a@b.com&token=SECRET', origin)
    ).toBe('/sign-in')
    expect(buildSignInRedirectHref('/user/reset?token=SECRET', origin)).toBe(
      '/sign-in'
    )
    expect(
      buildSignInRedirectHref('/oauth/github?code=1&state=2', origin)
    ).toBe('/sign-in')
    expect(buildSignInRedirectHref('/SIGN-IN', origin)).toBe('/sign-in')
    expect(buildSignInRedirectHref('/sign-in/', origin)).toBe('/sign-in')
    expect(buildSignInRedirectHref('/otp', origin)).toBe('/sign-in')
    expect(
      buildSignInRedirectHref('https://attacker.example/cli/login', origin)
    ).toBe('/sign-in')
  })
})

describe('saved authentication language', () => {
  const user: AuthUser = { id: 1, username: 'user', role: 1 }

  test('prefers the explicit user language', () => {
    expect(
      getSavedLanguage({
        ...user,
        language: 'ja',
        setting: { language: 'fr' },
      })
    ).toBe('ja')
  })

  test('reads object and JSON string settings', () => {
    expect(getSavedLanguage({ ...user, setting: { language: 'fr' } })).toBe(
      'fr'
    )
    expect(getSavedLanguage({ ...user, setting: '{"language":"ru"}' })).toBe(
      'ru'
    )
  })

  test('ignores malformed and non-string setting languages', () => {
    expect(getSavedLanguage({ ...user, setting: '{' })).toBe(undefined)
    expect(getSavedLanguage({ ...user, setting: { language: 123 } })).toBe(
      undefined
    )
  })
})
