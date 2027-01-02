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
import { AxiosError, AxiosHeaders, type InternalAxiosRequestConfig } from 'axios'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '../http-client'

const mocks = vi.hoisted(() => ({
  refreshAuthentication: vi.fn(),
}))

vi.mock('@/lib/auth-session', () => ({
  applyAuthRotation: vi.fn(),
  clearAuthentication: vi.fn(),
  getFreshAuthHeaders: vi.fn().mockResolvedValue({}),
  refreshAuthentication: mocks.refreshAuthentication,
  tryDesktopEmbedSsoExchange: vi.fn().mockResolvedValue(null),
}))

vi.mock('@/lib/desktop-embed', () => ({
  isDesktopEmbedMode: () => false,
}))

vi.mock('@/lib/handle-server-error', () => ({
  handleServerError: vi.fn(),
}))

const originalLocation = window.location
const originalAdapter = api.defaults.adapter

function mockLocation(url: string) {
  const parsed = new URL(url)
  const replace = vi.fn()
  Object.defineProperty(window, 'location', {
    configurable: true,
    value: {
      origin: parsed.origin,
      pathname: parsed.pathname,
      search: parsed.search,
      hash: parsed.hash,
      href: parsed.href,
      replace,
    },
  })
  return replace
}

function rejectUnauthorized(config: InternalAxiosRequestConfig) {
  return Promise.reject(
    new AxiosError('Unauthorized', 'ERR_BAD_REQUEST', config, undefined, {
      status: 401,
      statusText: 'Unauthorized',
      headers: new AxiosHeaders(),
      config,
      data: { success: false, message: 'Session expired!' },
    })
  )
}

describe('http-client 401 sign-in redirect preservation', () => {
  beforeEach(() => {
    mocks.refreshAuthentication.mockResolvedValue({ kind: 'anonymous' })
    api.defaults.adapter = rejectUnauthorized
  })

  afterEach(() => {
    api.defaults.adapter = originalAdapter
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: originalLocation,
    })
    vi.restoreAllMocks()
  })

  it('preserves /cli/login with user_code query when refresh fails on 401', async () => {
    const replace = mockLocation(
      'https://console.example.com/cli/login?user_code=ABCD-EFGH'
    )
    await expect(
      api.post('/api/verify', { method: 'session' }, { skipErrorHandler: true })
    ).rejects.toThrow()
    expect(replace).toHaveBeenCalledWith(
      '/sign-in?redirect=%2Fcli%2Flogin%3Fuser_code%3DABCD-EFGH'
    )
  })

  it('omits redirect parameter when 401 occurs on root or auth routes', async () => {
    const replaceRoot = mockLocation('https://console.example.com/')
    await expect(
      api.get('/api/user/self', { skipErrorHandler: true })
    ).rejects.toThrow()
    expect(replaceRoot).toHaveBeenCalledWith('/sign-in')

    const replaceOtp = mockLocation('https://console.example.com/otp')
    await expect(
      api.get('/api/user/self', { skipErrorHandler: true })
    ).rejects.toThrow()
    expect(replaceOtp).toHaveBeenCalledWith('/sign-in')
  })
})
