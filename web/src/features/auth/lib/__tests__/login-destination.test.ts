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

import { isOAuthConsentRedirect, resolveAuthRedirect } from '../auth-redirect'

const origin = 'https://omnimux.ai'

describe('login destination', () => {
  test.each([
    undefined,
    '',
    'https://outside.example/path',
    '//outside.example',
  ])('returns to the homepage for absent or unsafe target %s', (target) => {
    expect(resolveAuthRedirect(target, origin)).toBe('/')
  })

  test.each([
    '/dashboard/overview',
    '/cli/login?code=example',
    '/influencer?tab=history#recent',
  ])('preserves an explicitly requested internal destination %s', (target) => {
    expect(resolveAuthRedirect(target, origin)).toBe(target)
  })

  test('normalizes an explicit same-origin URL', () => {
    expect(
      resolveAuthRedirect('https://omnimux.ai/influencer?tab=history', origin)
    ).toBe('/influencer?tab=history')
  })

  test('recognizes OAuth consent redirects', () => {
    expect(isOAuthConsentRedirect('/oauth/consent?flow=flow-1')).toBe(true)
    expect(isOAuthConsentRedirect('/oauth/consent')).toBe(true)
    expect(isOAuthConsentRedirect('/oauth/github')).toBe(false)
    expect(isOAuthConsentRedirect(undefined)).toBe(false)
  })
})
