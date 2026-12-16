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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  applyAuthBundle,
  clearAuthentication,
  resolveAuthentication,
  tryDesktopEmbedSsoExchange,
} from '@/lib/auth-session'
import {
  getDesktopEmbedBridge,
  isDesktopEmbedMode,
  type DesktopEmbedBridge,
} from '@/lib/desktop-embed'
import { api } from '@/lib/http-client'
import type { AuthBundle } from '@/stores/auth-store'

const { authPostSpy } = vi.hoisted(() => ({
  authPostSpy: vi.fn(),
}))

vi.mock('axios', async (importOriginal) => {
  const actual = await importOriginal<typeof import('axios')>()
  return {
    ...actual,
    default: {
      ...actual.default,
      create: (...args: unknown[]) => {
        const instance = actual.default.create(
          ...(args as Parameters<typeof actual.default.create>)
        )
        instance.post = authPostSpy as unknown as typeof instance.post
        return instance
      },
    },
  }
})

function makeBundle(userId: number, username: string): AuthBundle {
  return {
    access_token: `jwt-user-${userId}`,
    token_type: 'Bearer',
    access_expires_at: Math.floor(Date.now() / 1000) + 3600,
    user: {
      id: userId,
      username,
      role: 1,
      status: 1,
      email: `${username}@example.com`,
      quota: 100000,
      used_quota: 0,
      group: 'default',
    } as AuthBundle['user'],
    session: {
      sid: `00000000-0000-4000-8000-00000000000${userId}`,
      current: true,
      login_method: 'desktop_embed',
      ip: '127.0.0.1',
      user_agent: 'Desktop',
      created_at: 1,
      last_active_at: 1,
      expires_at: Math.floor(Date.now() / 1000) + 86400,
    },
  }
}

function installBridge(
  overrides: Partial<DesktopEmbedBridge> = {}
): DesktopEmbedBridge {
  const bridge: DesktopEmbedBridge = {
    protocolVersion: 1,
    surface: 'influencer',
    getExpectedUserId: () => 42,
    getLocale: () => 'zh',
    onLocaleChange: () => () => {},
    requestSsoTicket: async () => 'ticket-abc',
    onTaskEvent: () => () => {},
    saveToDesktopAssets: async () => ({ ok: true }),
    sendToChat: async () => ({ ok: true }),
    openExternal: () => {},
    ...overrides,
  }
  window.omnimuxDesktopEmbed = bridge
  return bridge
}

describe('desktop-embed bridge and SSO resolution', () => {
  beforeEach(() => {
    authPostSpy.mockReset()
    clearAuthentication(false, 'idle')
    delete window.omnimuxDesktopEmbed
  })

  afterEach(() => {
    vi.restoreAllMocks()
    delete window.omnimuxDesktopEmbed
  })

  it('detects bridge mode and rejects incomplete bridges', () => {
    expect(getDesktopEmbedBridge()).toBeNull()
    expect(isDesktopEmbedMode()).toBe(false)
    expect(isDesktopEmbedMode('desktop')).toBe(true)

    window.omnimuxDesktopEmbed = {
      protocolVersion: 2,
    } as unknown as DesktopEmbedBridge
    expect(getDesktopEmbedBridge()).toBeNull()

    const installed = installBridge()
    expect(getDesktopEmbedBridge()).toBe(installed)
    expect(isDesktopEmbedMode()).toBe(true)
  })

  it('uses fast-path when cached auth matches expected desktop user', async () => {
    installBridge({ getExpectedUserId: () => 42 })
    applyAuthBundle(makeBundle(42, 'alice'), false)

    const res = await resolveAuthentication()
    expect(res.kind).toBe('authenticated')
    if (res.kind === 'authenticated') {
      expect(res.bundle.user.id).toBe(42)
    }
    expect(authPostSpy).not.toHaveBeenCalled()
  })

  it('exchanges one-time SSO ticket when anonymous', async () => {
    const bridge = installBridge({
      getExpectedUserId: () => 7,
      requestSsoTicket: vi.fn(async () => 'ticket-user-7'),
    })
    const expectedBundle = makeBundle(7, 'alice')
    authPostSpy.mockImplementation(
      async (url: string, body?: { ticket?: string }) => {
        if (url === '/api/user/auth/refresh') {
          return {
            status: 401,
            data: { success: false, code: 'AUTH_UNAUTHORIZED' },
          }
        }
        if (url === '/api/user/auth/desktop-embed/exchange') {
          expect(body?.ticket).toBe('ticket-user-7')
          return { status: 200, data: { success: true, data: expectedBundle } }
        }
        throw new Error(`unexpected URL ${url}`)
      }
    )

    const res = await resolveAuthentication()
    expect(res.kind).toBe('authenticated')
    if (res.kind === 'authenticated') {
      expect(res.bundle.user.id).toBe(7)
    }
    expect(bridge.requestSsoTicket).toHaveBeenCalledTimes(1)
  })

  it('re-exchanges SSO ticket when cached user differs from expectedUserId', async () => {
    installBridge({
      getExpectedUserId: () => 9,
      requestSsoTicket: vi.fn(async () => 'ticket-user-9'),
    })
    applyAuthBundle(makeBundle(4, 'old-user'), false)
    const expectedBundle = makeBundle(9, 'new-user')

    authPostSpy.mockImplementation(async (url: string) => {
      if (url === '/api/user/auth/refresh') {
        return {
          status: 200,
          data: { success: true, data: makeBundle(4, 'old-user') },
        }
      }
      if (url === '/api/user/auth/desktop-embed/exchange') {
        return { status: 200, data: { success: true, data: expectedBundle } }
      }
      throw new Error(`unexpected URL ${url}`)
    })

    const res = await resolveAuthentication()
    expect(res.kind).toBe('authenticated')
    if (res.kind === 'authenticated') {
      expect(res.bundle.user.id).toBe(9)
    }
  })

  it('falls back gracefully to anonymous if SSO endpoint returns 404', async () => {
    installBridge({
      getExpectedUserId: () => 7,
      requestSsoTicket: vi.fn(async () => 'ticket-404'),
    })
    authPostSpy.mockImplementation(async (url: string) => {
      if (url === '/api/user/auth/refresh') {
        return { status: 401, data: { success: false } }
      }
      if (url === '/api/user/auth/desktop-embed/exchange') {
        throw Object.assign(new Error('Not Found'), {
          response: { status: 404 },
        })
      }
      throw new Error(`unexpected URL ${url}`)
    })

    const res = await resolveAuthentication()
    expect(res.kind).toBe('anonymous')
  })

  it('clears cached session and skips cookies when host expectedUserId is null', async () => {
    installBridge({
      getExpectedUserId: () => null,
      requestSsoTicket: vi.fn(async () => 'should-not-request'),
    })
    applyAuthBundle(makeBundle(42, 'stale-user'), false)

    const res = await resolveAuthentication()
    expect(res.kind).toBe('anonymous')
    expect(authPostSpy).not.toHaveBeenCalled()
  })

  it('clears mismatched cached user and falls back to SSO ticket even if refresh encounters transient error', async () => {
    const bridge = installBridge({
      getExpectedUserId: () => 99,
      requestSsoTicket: vi.fn(async () => 'ticket-user-99'),
    })
    applyAuthBundle(makeBundle(12, 'wrong-user'), false)
    const targetBundle = makeBundle(99, 'target-user')

    authPostSpy.mockImplementation(async (url: string) => {
      if (url === '/api/user/auth/refresh') {
        throw Object.assign(new Error('Network timeout'), {
          code: 'ECONNABORTED',
        })
      }
      if (url === '/api/user/auth/desktop-embed/exchange') {
        return { status: 200, data: { success: true, data: targetBundle } }
      }
      throw new Error(`unexpected URL ${url}`)
    })

    const res = await resolveAuthentication()
    expect(res.kind).toBe('authenticated')
    if (res.kind === 'authenticated') {
      expect(res.bundle.user.id).toBe(99)
    }
    expect(bridge.requestSsoTicket).toHaveBeenCalledTimes(1)
  })

  it('rejects SSO exchange bundles whose user.id mismatches expectedUserId', async () => {
    installBridge({
      getExpectedUserId: () => 50,
      requestSsoTicket: vi.fn(async () => 'ticket-user-50'),
    })
    applyAuthBundle(makeBundle(10, 'stale-user'), false)
    authPostSpy.mockImplementation(async (url: string) => {
      if (url === '/api/user/auth/desktop-embed/exchange') {
        return {
          status: 200,
          data: { success: true, data: makeBundle(10, 'wrong-user') },
        }
      }
      throw new Error(`unexpected URL ${url}`)
    })

    const res = await tryDesktopEmbedSsoExchange()
    expect(res).toBeNull()
  })

  it('detects ?embed=desktop from window.location.search without bridge and handles 401 SSO recovery/no-redirect', async () => {
    const originalLocation = window.location
    const replaceSpy = vi.fn()
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: {
        ...originalLocation,
        pathname: '/influencer',
        search: '?embed=desktop',
        origin: 'https://omnimux.ai',
        replace: replaceSpy,
      },
    })

    const originalAdapter = api.defaults.adapter
    try {
      // Without bridge, ?embed=desktop still enables embed mode and suppresses /sign-in redirect on 401.
      expect(getDesktopEmbedBridge()).toBeNull()
      expect(isDesktopEmbedMode()).toBe(true)

      authPostSpy.mockImplementation(async (url: string) => {
        if (url === '/api/user/auth/refresh') {
          return { status: 401, data: { success: false } }
        }
        throw new Error(`unexpected URL ${url}`)
      })
      api.defaults.adapter = async (config) => {
        throw {
          isAxiosError: true,
          config,
          response: { status: 401, data: { message: 'Unauthorized' } },
        }
      }

      await expect(
        api.get('/api/user/self', { skipErrorHandler: true })
      ).rejects.toBeDefined()
      expect(replaceSpy).not.toHaveBeenCalled()

      // With bridge installed, 401 refresh failure falls back to tryDesktopEmbedSsoExchange() and retries.
      installBridge({
        getExpectedUserId: () => 77,
        requestSsoTicket: vi.fn(async () => 'ticket-401-recover'),
      })
      const recoveredBundle = makeBundle(77, 'recovered')
      authPostSpy.mockImplementation(async (url: string) => {
        if (url === '/api/user/auth/refresh') {
          return { status: 401, data: { success: false } }
        }
        if (url === '/api/user/auth/desktop-embed/exchange') {
          return { status: 200, data: { success: true, data: recoveredBundle } }
        }
        throw new Error(`unexpected URL ${url}`)
      })
      let attempt = 0
      api.defaults.adapter = async (config) => {
        attempt += 1
        if (attempt === 1) {
          throw {
            isAxiosError: true,
            config,
            response: { status: 401, data: { message: 'Expired' } },
          }
        }
        return {
          status: 200,
          statusText: 'OK',
          headers: {},
          config,
          data: { success: true, data: { ok: true } },
        }
      }

      const recovered = await api.get<{ success: boolean }>('/api/user/self', {
        skipErrorHandler: true,
      })
      expect(attempt).toBe(2)
      expect(recovered.data.success).toBe(true)
      expect(replaceSpy).not.toHaveBeenCalled()
    } finally {
      api.defaults.adapter = originalAdapter
      Object.defineProperty(window, 'location', {
        configurable: true,
        value: originalLocation,
      })
    }
  })
})
