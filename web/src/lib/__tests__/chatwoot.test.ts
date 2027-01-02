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
  initChatwoot,
  readChatwootConfig,
  resetChatwootControllerForTest,
  shouldSuppressChatwoot,
  syncChatwootLocale,
  syncChatwootRoute,
  syncChatwootUser,
  toChatwootLocale,
} from '../chatwoot'

function mountConfigScript(payload: string) {
  const existing = document.querySelector('#omnimux-chatwoot-config')
  existing?.remove()
  const script = document.createElement('script')
  script.id = 'omnimux-chatwoot-config'
  script.type = 'application/json'
  script.textContent = payload
  document.head.append(script)
}

function flushIdleLoad() {
  vi.advanceTimersByTime(8000)
  vi.runOnlyPendingTimers()
}

async function flushMicrotasks() {
  await Promise.resolve()
  await Promise.resolve()
}

function dispatchWidgetLoaded(origin: string) {
  window.dispatchEvent(
    new MessageEvent('message', {
      origin,
      data: `chatwoot-widget:${JSON.stringify({ event: 'loaded', config: {} })}`,
    })
  )
}

describe('chatwoot integration bridge', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    resetChatwootControllerForTest()
    document.querySelector('#omnimux-chatwoot-config')?.remove()
    document.documentElement.lang = 'en'
  })

  afterEach(() => {
    resetChatwootControllerForTest()
    document.querySelector('#omnimux-chatwoot-config')?.remove()
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('maps landing and console language codes to Chatwoot locales', () => {
    expect(toChatwootLocale('zhCN')).toBe('zh_CN')
    expect(toChatwootLocale('zh-CN')).toBe('zh_CN')
    expect(toChatwootLocale('zh-Hans')).toBe('zh_CN')
    expect(toChatwootLocale('zh')).toBe('zh_CN')
    expect(toChatwootLocale('zhTW')).toBe('zh_TW')
    expect(toChatwootLocale('zh-TW')).toBe('zh_TW')
    expect(toChatwootLocale('zh-Hant')).toBe('zh_TW')
    expect(toChatwootLocale('en-US')).toBe('en')
    expect(toChatwootLocale('ja')).toBe('ja')
    expect(toChatwootLocale('fr-FR')).toBe('fr')
    expect(toChatwootLocale('ru')).toBe('ru')
    expect(toChatwootLocale('vi')).toBe('vi')
    expect(toChatwootLocale('es-ES')).toBe('es')
    expect(toChatwootLocale('id')).toBe('id')
    expect(toChatwootLocale('unknown')).toBe('en')
    expect(toChatwootLocale(undefined)).toBe('en')
  })

  it('validates and normalizes DOM-injected Chatwoot configuration', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com///',
        websiteToken: ' cw_token_abc ',
        darkMode: 'auto',
      })
    )
    expect(readChatwootConfig()).toEqual({
      baseUrl: 'https://chat.example.com',
      websiteToken: 'cw_token_abc',
      darkMode: 'auto',
    })

    mountConfigScript(
      JSON.stringify({
        baseUrl: 'javascript:alert(1)',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )
    expect(readChatwootConfig()).toBeNull()

    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'bad token',
      })
    )
    expect(readChatwootConfig()).toBeNull()
  })

  it('loads sdk.js once across repeated init calls and applies queued user on chatwoot:ready', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )

    initChatwoot({ locale: 'zh-CN' })
    initChatwoot({ locale: 'zhTW' })
    syncChatwootUser({
      id: 42,
      username: 'alice',
      display_name: '',
      email: ' ',
      group: 'vip',
      chatwoot_identifier_hash: 'hmac-42',
    })
    flushIdleLoad()

    const scripts = document.querySelectorAll('#chatwoot-sdk-script')
    expect(scripts).toHaveLength(1)
    const sdkScript = scripts[0] as HTMLScriptElement
    expect(sdkScript.src).toBe('https://chat.example.com/packs/js/sdk.js')

    const win = window as unknown as {
      chatwootSettings?: Record<string, unknown>
      chatwootSDK?: { run: (opts: unknown) => void }
      $chatwoot?: {
        setUser: (id: string, user: Record<string, unknown>) => void
        setCustomAttributes: (attrs: Record<string, string>) => void
        setLocale: (locale: string) => void
        setColorScheme: (mode: string) => void
        reset: () => void
      }
    }
    expect(win.chatwootSettings).toMatchObject({
      hideMessageBubble: false,
      position: 'right',
      type: 'standard',
      darkMode: 'dark',
      locale: 'zh_TW',
      useBrowserLanguage: false,
    })

    const runSpy = vi.fn()
    const setUserSpy = vi.fn()
    const setAttrsSpy = vi.fn()
    const setLocaleSpy = vi.fn()
    const setColorSpy = vi.fn()
    win.chatwootSDK = { run: runSpy }
    win.$chatwoot = {
      setUser: setUserSpy,
      setCustomAttributes: setAttrsSpy,
      setLocale: setLocaleSpy,
      setColorScheme: setColorSpy,
      reset: vi.fn(),
    }

    sdkScript.dispatchEvent(new Event('load'))
    expect(runSpy).toHaveBeenCalledWith({
      websiteToken: 'cw_token_abc',
      baseUrl: 'https://chat.example.com',
    })

    window.dispatchEvent(new Event('chatwoot:ready'))
    expect(setColorSpy).toHaveBeenCalledWith('dark')
    expect(setLocaleSpy).toHaveBeenCalledWith('zh_TW')
    expect(setUserSpy).toHaveBeenCalledWith('42', {
      name: 'alice',
      identifier_hash: 'hmac-42',
    })
    expect(setAttrsSpy).toHaveBeenCalledWith({
      username: 'alice',
      group: 'vip',
    })

    syncChatwootLocale('ja')
    expect(setLocaleSpy).toHaveBeenLastCalledWith('ja')
  })

  it('clears SDK identity fields and recovers via widget loaded postMessage after reset() on switch or logout', async () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )

    const widgetState: {
      user?: Record<string, unknown>
      identifier?: string
      locale?: string
      darkMode?: string
      setUser: (id: string, user: Record<string, unknown>) => void
      setCustomAttributes: (attrs: Record<string, string>) => void
      setLocale: (locale: string) => void
      setColorScheme: (mode: string) => void
      reset: () => void
    } = {
      setUser: vi.fn((id, user) => {
        widgetState.identifier = id
        widgetState.user = user
      }),
      setCustomAttributes: vi.fn(),
      setLocale: vi.fn(),
      setColorScheme: vi.fn(),
      reset: vi.fn(() => {
        // Upstream Chatwoot requires $chatwoot.user and $chatwoot.identifier
        // to already be absent before reload so events.loaded will not resend them.
        expect(widgetState.user).toBeUndefined()
        expect(widgetState.identifier).toBeUndefined()
      }),
    }

    const win = window as unknown as {
      chatwootSDK?: { run: (opts: unknown) => void }
      $chatwoot?: typeof widgetState
    }
    win.chatwootSDK = { run: vi.fn() }
    win.$chatwoot = widgetState

    initChatwoot({ locale: 'en' })
    flushIdleLoad()
    document
      .querySelector('#chatwoot-sdk-script')
      ?.dispatchEvent(new Event('load'))
    window.dispatchEvent(new Event('chatwoot:ready'))

    syncChatwootUser({
      id: 1,
      username: 'first',
      display_name: 'First User',
      email: 'first@example.com',
    })
    expect(widgetState.setUser).toHaveBeenCalledTimes(1)

    // Switch account: triggers reset() and waits for reloaded iframe's loaded postMessage
    // (upstream Chatwoot sets resetTriggered=true and never fires chatwoot:ready again).
    syncChatwootUser({
      id: 2,
      username: 'second',
      display_name: 'Second User',
      email: 'second@example.com',
      chatwoot_identifier_hash: 'hmac-2',
    })
    expect(widgetState.reset).toHaveBeenCalledTimes(1)
    expect(widgetState.setUser).toHaveBeenCalledTimes(1)

    // Foreign-origin messages must be ignored.
    dispatchWidgetLoaded('https://evil.example')
    await flushMicrotasks()
    expect(widgetState.setUser).toHaveBeenCalledTimes(1)

    // Valid origin loaded postMessage completes reset without chatwoot:ready.
    dispatchWidgetLoaded('https://chat.example.com')
    await flushMicrotasks()
    expect(widgetState.setUser).toHaveBeenCalledTimes(2)
    expect(widgetState.setUser).toHaveBeenLastCalledWith('2', {
      name: 'Second User',
      email: 'second@example.com',
      identifier_hash: 'hmac-2',
    })

    // Logout triggers reset(), and a later SPA re-login + locale sync must still work.
    syncChatwootUser(null)
    expect(widgetState.reset).toHaveBeenCalledTimes(2)
    dispatchWidgetLoaded('https://chat.example.com')
    await flushMicrotasks()

    syncChatwootUser({
      id: 3,
      username: 'third',
      display_name: 'Third User',
      email: 'third@example.com',
    })
    expect(widgetState.setUser).toHaveBeenCalledTimes(3)
    expect(widgetState.setUser).toHaveBeenLastCalledWith('3', {
      name: 'Third User',
      email: 'third@example.com',
    })

    syncChatwootLocale('fr')
    expect(widgetState.setLocale).toHaveBeenLastCalledWith('fr')
  })

  it('injects host frame stylesheet once and syncs color scheme on html theme class changes', async () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'auto',
      })
    )

    document.documentElement.classList.add('light')
    document.documentElement.classList.remove('dark')

    initChatwoot({ locale: 'zh-CN' })
    flushIdleLoad()

    expect(
      document.querySelectorAll('#omnimux-chatwoot-host-style')
    ).toHaveLength(1)
    expect(
      document.querySelector('#omnimux-chatwoot-host-style')?.textContent
    ).toContain('#6757e7')

    const iframePostMessages: Array<{ msg: unknown; origin: string }> = []
    const iframe = document.createElement('iframe')
    iframe.id = 'chatwoot_live_chat_widget'
    Object.defineProperty(iframe, 'contentWindow', {
      value: {
        postMessage: (msg: unknown, origin: string) => {
          iframePostMessages.push({ msg, origin })
        },
      },
    })
    document.body.append(iframe)

    const setColorSpy = vi.fn()
    const win = window as unknown as {
      chatwootSettings?: { darkMode?: string }
      chatwootSDK?: { run: (opts: unknown) => void }
      $chatwoot?: {
        darkMode?: string
        setUser: () => void
        setCustomAttributes: () => void
        setLocale: () => void
        setColorScheme?: (mode: string) => void
        reset: () => void
      }
    }
    expect(win.chatwootSettings?.darkMode).toBe('light')

    win.chatwootSDK = { run: vi.fn() }
    win.$chatwoot = {
      setUser: vi.fn(),
      setCustomAttributes: vi.fn(),
      setLocale: vi.fn(),
      setColorScheme: setColorSpy,
      reset: vi.fn(),
    }

    document
      .querySelector('#chatwoot-sdk-script')
      ?.dispatchEvent(new Event('load'))
    window.dispatchEvent(new Event('chatwoot:ready'))
    expect(setColorSpy).toHaveBeenLastCalledWith('light')

    document.documentElement.classList.remove('light')
    document.documentElement.classList.add('dark')
    await flushMicrotasks()
    expect(setColorSpy).toHaveBeenLastCalledWith('dark')

    // Fallback to direct iframe postMessage when $chatwoot.setColorScheme is absent.
    delete win.$chatwoot.setColorScheme
    document.documentElement.classList.remove('dark')
    document.documentElement.classList.add('light')
    await flushMicrotasks()
    expect(iframePostMessages.at(-1)).toEqual({
      msg: `chatwoot-widget:${JSON.stringify({
        event: 'set-color-scheme',
        darkMode: 'light',
      })}`,
      origin: 'https://chat.example.com',
    })

    iframe.remove()
    document.documentElement.classList.remove('light', 'dark')
    resetChatwootControllerForTest()
    expect(document.querySelector('#omnimux-chatwoot-host-style')).toBeNull()
  })

  it.each([
    { pathname: '/sign-in', expected: true },
    { pathname: '/SIGN-IN/?redirect=%2Fwallet', expected: true },
    { pathname: '/login', expected: true },
    { pathname: '/sign-up', expected: true },
    { pathname: '/register', expected: true },
    { pathname: '/forgot-password', expected: true },
    { pathname: '/reset', expected: true },
    { pathname: '/user/reset', expected: true },
    { pathname: '/otp', expected: true },
    { pathname: '/oauth', expected: true },
    { pathname: '/oauth/consent', expected: true },
    { pathname: '/oauth/github', expected: true },
    { pathname: '/cli/login', expected: true },
    { pathname: '/setup', expected: true },
    { pathname: '/chat/0', expected: true },
    { pathname: '/chat2link', expected: true },
    { pathname: '/console/chat/0', expected: true },
    { pathname: '/playground', expected: true },
    { pathname: '/console/playground', expected: true },
    { pathname: '/influencer', expected: true },
    { pathname: '/401', expected: true },
    { pathname: '/403', expected: true },
    { pathname: '/404', expected: true },
    { pathname: '/500', expected: true },
    { pathname: '/503', expected: true },
    { pathname: '/forbidden', expected: true },
    { pathname: '/errors/not-found', expected: true },
    { pathname: '/hosted-admin/orders', expected: true },
    { pathname: '/system-settings/billing/payment', expected: true },
    { pathname: '/system-info', expected: true },
    { pathname: '/task-plugins', expected: true },
    { pathname: '/channels', expected: true },
    { pathname: '/users', expected: true },
    { pathname: '/redemption-codes', expected: true },
    { pathname: '/subscriptions', expected: true },
    { pathname: '/models/deployments', expected: true },
    { pathname: '/', expected: false },
    { pathname: '/ai-influencer-studio', expected: false },
    { pathname: '/pricing', expected: false },
    { pathname: '/pricing/seedance-2-5', expected: false },
    { pathname: '/mcp', expected: false },
    { pathname: '/zh/mcp', expected: false },
    { pathname: '/cli', expected: false },
    { pathname: '/zh/cli', expected: false },
    { pathname: '/skills', expected: false },
    { pathname: '/tools/tiktok-video-downloader', expected: false },
    { pathname: '/inspiration/models/seedance', expected: false },
    { pathname: '/s/share-123', expected: false },
    { pathname: '/guides/create-ai-character', expected: false },
    { pathname: '/dashboard', expected: false },
    { pathname: '/wallet', expected: false },
    { pathname: '/profile', expected: false },
    { pathname: '/security', expected: false },
    { pathname: '/keys', expected: false },
    { pathname: '/usage-logs', expected: false },
    { pathname: '/usage-logs/audit', expected: false },
    { pathname: '/terms', expected: false },
    { pathname: '/privacy', expected: false },
    { pathname: '/refunds', expected: false },
  ])(
    'classifies route $pathname suppression as $expected',
    ({ pathname, expected }) => {
      expect(shouldSuppressChatwoot(pathname)).toBe(expected)
    }
  )

  it('always suppresses Chatwoot on 404 or error matches regardless of pathname', () => {
    expect(
      shouldSuppressChatwoot('/pricing/missing-model', {
        isNotFoundOrError: true,
      })
    ).toBe(true)
  })

  it('skips sdk.js on suppressed entry routes and loads lazily when moving to an allowed route', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )

    initChatwoot({ locale: 'en', pathname: '/sign-in' })
    flushIdleLoad()

    expect(document.querySelector('#chatwoot-sdk-script')).toBeNull()
    expect(document.documentElement.dataset.chatwootHidden).toBe('true')
    expect(document.documentElement.dataset.chatwootVisible).toBeUndefined()

    syncChatwootRoute('/wallet')
    expect(document.documentElement.dataset.chatwootHidden).toBeUndefined()
    expect(document.documentElement.dataset.chatwootVisible).toBe('true')

    flushIdleLoad()
    expect(document.querySelectorAll('#chatwoot-sdk-script')).toHaveLength(1)
  })

  it('closes and hides an open ready widget on SPA transition to suppressed routes and restores on allowed routes', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )

    const toggleSpy = vi.fn()
    const toggleBubbleSpy = vi.fn()
    const win = window as unknown as {
      chatwootSettings?: { hideMessageBubble?: boolean }
      chatwootSDK?: { run: (opts: unknown) => void }
      $chatwoot?: {
        setUser: () => void
        setCustomAttributes: () => void
        setLocale: () => void
        setColorScheme: () => void
        toggle: (state?: 'open' | 'close') => void
        toggleBubbleVisibility: (visibility: 'show' | 'hide') => void
        reset: () => void
      }
    }
    win.chatwootSDK = { run: vi.fn() }
    win.$chatwoot = {
      setUser: vi.fn(),
      setCustomAttributes: vi.fn(),
      setLocale: vi.fn(),
      setColorScheme: vi.fn(),
      toggle: toggleSpy,
      toggleBubbleVisibility: toggleBubbleSpy,
      reset: vi.fn(),
    }

    initChatwoot({ locale: 'en', pathname: '/' })
    flushIdleLoad()
    document
      .querySelector('#chatwoot-sdk-script')
      ?.dispatchEvent(new Event('load'))
    window.dispatchEvent(new Event('chatwoot:ready'))

    expect(toggleBubbleSpy).toHaveBeenLastCalledWith('show')
    expect(document.documentElement.dataset.chatwootVisible).toBe('true')
    expect(document.documentElement.dataset.chatwootHidden).toBeUndefined()

    syncChatwootRoute('/sign-in')
    expect(toggleSpy).toHaveBeenLastCalledWith('close')
    expect(toggleBubbleSpy).toHaveBeenLastCalledWith('hide')
    expect(win.chatwootSettings?.hideMessageBubble).toBe(true)
    expect(document.documentElement.dataset.chatwootHidden).toBe('true')
    expect(document.documentElement.dataset.chatwootVisible).toBeUndefined()

    syncChatwootRoute('/dashboard')
    expect(toggleBubbleSpy).toHaveBeenLastCalledWith('show')
    expect(toggleSpy).toHaveBeenCalledTimes(1)
    expect(win.chatwootSettings?.hideMessageBubble).toBe(false)
    expect(document.documentElement.dataset.chatwootHidden).toBeUndefined()
    expect(document.documentElement.dataset.chatwootVisible).toBe('true')
  })

  it('aborts pending idle sdk load when navigating to a suppressed route and hides on late ready', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )

    initChatwoot({ locale: 'en', pathname: '/' })
    syncChatwootRoute('/influencer')
    flushIdleLoad()
    expect(document.querySelector('#chatwoot-sdk-script')).toBeNull()

    syncChatwootRoute('/pricing')
    flushIdleLoad()
    const script = document.querySelector('#chatwoot-sdk-script')
    expect(script).not.toBeNull()

    // Navigate to a suppressed route after sdk.js is injected but before load/ready.
    const toggleSpy = vi.fn()
    const toggleBubbleSpy = vi.fn()
    const win = window as unknown as {
      chatwootSettings?: { hideMessageBubble?: boolean }
      chatwootSDK?: { run: (opts: unknown) => void }
      $chatwoot?: {
        setUser: () => void
        setCustomAttributes: () => void
        setLocale: () => void
        setColorScheme: () => void
        toggle: (state?: 'open' | 'close') => void
        toggleBubbleVisibility: (visibility: 'show' | 'hide') => void
        reset: () => void
      }
    }
    win.chatwootSDK = { run: vi.fn() }
    win.$chatwoot = {
      setUser: vi.fn(),
      setCustomAttributes: vi.fn(),
      setLocale: vi.fn(),
      setColorScheme: vi.fn(),
      toggle: toggleSpy,
      toggleBubbleVisibility: toggleBubbleSpy,
      reset: vi.fn(),
    }

    syncChatwootRoute('/channels')
    script?.dispatchEvent(new Event('load'))
    expect(win.chatwootSettings?.hideMessageBubble).toBe(true)

    window.dispatchEvent(new Event('chatwoot:ready'))
    expect(toggleSpy).toHaveBeenLastCalledWith('close')
    expect(toggleBubbleSpy).toHaveBeenLastCalledWith('hide')
    expect(document.documentElement.dataset.chatwootHidden).toBe('true')
  })

  it('injects higher-specificity centering rules for resized non-expanded launcher and close icons', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )

    initChatwoot({ locale: 'en', pathname: '/' })
    const styleEl = document.querySelector('#omnimux-chatwoot-host-style')
    expect(styleEl).not.toBeNull()
    const css = styleEl?.textContent ?? ''

    expect(css).toContain('.woot-widget-bubble:not(.woot-widget--expanded)')
    expect(css).toMatch(
      /\.woot-widget-bubble:not\(\.woot-widget--expanded\)\s*\{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;[^}]*justify-content:\s*center;/s
    )
    expect(css).toMatch(
      /\.woot-widget-bubble:not\(\.woot-widget--expanded\)\s+svg\s*\{[^}]*margin:\s*0\s*!important;/s
    )
    expect(css).toContain(
      '.woot-widget-bubble:not(.woot-widget--expanded).woot--close:before'
    )
    expect(css).toContain(
      '.woot-widget-bubble:not(.woot-widget--expanded).woot--close:after'
    )
    expect(css).toContain('left: calc(50% - 1px);')
    expect(css).toContain('top: calc(50% - 12px);')
  })

  it('never marks chatwootVisible when Chatwoot config is absent', () => {
    initChatwoot({ locale: 'en', pathname: '/keys' })
    expect(document.documentElement.dataset.chatwootVisible).toBeUndefined()
    expect(document.documentElement.dataset.chatwootHidden).toBeUndefined()

    syncChatwootRoute('/sign-in')
    expect(document.documentElement.dataset.chatwootHidden).toBe('true')
    expect(document.documentElement.dataset.chatwootVisible).toBeUndefined()
  })

  it('renders a facade button, opens immediately on click, and removes facade on ready', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )
    const toggleSpy = vi.fn()
    const win = window as unknown as {
      chatwootSDK?: { run: (opts: unknown) => void }
      $chatwoot?: {
        setUser: () => void
        setCustomAttributes: () => void
        setLocale: () => void
        setColorScheme: () => void
        toggle: (state?: 'open' | 'close') => void
        toggleBubbleVisibility: (visibility: 'show' | 'hide') => void
        reset: () => void
      }
    }
    win.chatwootSDK = { run: vi.fn() }
    win.$chatwoot = {
      setUser: vi.fn(),
      setCustomAttributes: vi.fn(),
      setLocale: vi.fn(),
      setColorScheme: vi.fn(),
      toggle: toggleSpy,
      toggleBubbleVisibility: vi.fn(),
      reset: vi.fn(),
    }

    initChatwoot({ locale: 'en', pathname: '/' })
    expect(document.querySelector('#chatwoot-sdk-script')).toBeNull()
    const facade = document.querySelector<HTMLButtonElement>(
      '#omnimux-chatwoot-facade'
    )
    expect(facade).not.toBeNull()

    // Clicking facade loads immediately without waiting 8s and opens on ready.
    facade?.click()
    expect(facade?.dataset.loading).toBe('true')
    expect(document.querySelectorAll('#chatwoot-sdk-script')).toHaveLength(1)

    document
      .querySelector('#chatwoot-sdk-script')
      ?.dispatchEvent(new Event('load'))
    window.dispatchEvent(new Event('chatwoot:ready'))
    expect(document.querySelector('#omnimux-chatwoot-facade')).toBeNull()
    expect(toggleSpy).toHaveBeenCalledWith('open')

    // SDK load error clears loading state and a subsequent click retries cleanly.
    resetChatwootControllerForTest()
    toggleSpy.mockClear()
    win.chatwootSDK = { run: vi.fn() }
    win.$chatwoot = {
      setUser: vi.fn(),
      setCustomAttributes: vi.fn(),
      setLocale: vi.fn(),
      setColorScheme: vi.fn(),
      toggle: toggleSpy,
      toggleBubbleVisibility: vi.fn(),
      reset: vi.fn(),
    }
    initChatwoot({ locale: 'en', pathname: '/' })
    const retryFacade = document.querySelector<HTMLButtonElement>(
      '#omnimux-chatwoot-facade'
    )
    retryFacade?.click()
    expect(retryFacade?.dataset.loading).toBe('true')
    expect(retryFacade?.getAttribute('aria-busy')).toBe('true')
    document
      .querySelector('#chatwoot-sdk-script')
      ?.dispatchEvent(new Event('error'))
    expect(retryFacade?.dataset.loading).toBeUndefined()
    expect(retryFacade?.getAttribute('aria-busy')).toBeNull()

    toggleSpy.mockClear()
    retryFacade?.click()
    expect(retryFacade?.dataset.loading).toBe('true')
    const retriedScript = document.querySelector('#chatwoot-sdk-script')
    expect(retriedScript).not.toBeNull()
    retriedScript?.dispatchEvent(new Event('load'))
    window.dispatchEvent(new Event('chatwoot:ready'))
    expect(document.querySelector('#omnimux-chatwoot-facade')).toBeNull()
    expect(toggleSpy).toHaveBeenCalledWith('open')
  })

  it('preloads after 8s post-load without auto-opening, and skips preload on constrained networks', () => {
    mountConfigScript(
      JSON.stringify({
        baseUrl: 'https://chat.example.com',
        websiteToken: 'cw_token_abc',
        darkMode: 'dark',
      })
    )
    const toggleSpy = vi.fn()
    const win = window as unknown as {
      chatwootSDK?: { run: (opts: unknown) => void }
      $chatwoot?: {
        setUser: () => void
        setCustomAttributes: () => void
        setLocale: () => void
        setColorScheme: () => void
        toggle: (state?: 'open' | 'close') => void
        toggleBubbleVisibility: (visibility: 'show' | 'hide') => void
        reset: () => void
      }
    }
    win.chatwootSDK = { run: vi.fn() }
    win.$chatwoot = {
      setUser: vi.fn(),
      setCustomAttributes: vi.fn(),
      setLocale: vi.fn(),
      setColorScheme: vi.fn(),
      toggle: toggleSpy,
      toggleBubbleVisibility: vi.fn(),
      reset: vi.fn(),
    }

    initChatwoot({ locale: 'en', pathname: '/' })
    vi.advanceTimersByTime(7999)
    expect(document.querySelector('#chatwoot-sdk-script')).toBeNull()
    vi.advanceTimersByTime(1)
    vi.runOnlyPendingTimers()
    expect(document.querySelectorAll('#chatwoot-sdk-script')).toHaveLength(1)
    document
      .querySelector('#chatwoot-sdk-script')
      ?.dispatchEvent(new Event('load'))
    window.dispatchEvent(new Event('chatwoot:ready'))
    expect(toggleSpy).not.toHaveBeenCalledWith('open')

    // Constrained connection skips background preload but facade click still loads.
    resetChatwootControllerForTest()
    const originalConnection = (
      navigator as Navigator & { connection?: unknown }
    ).connection
    Object.defineProperty(navigator, 'connection', {
      configurable: true,
      value: { saveData: true, effectiveType: '4g' },
    })
    try {
      initChatwoot({ locale: 'en', pathname: '/' })
      flushIdleLoad()
      expect(document.querySelector('#chatwoot-sdk-script')).toBeNull()
      document
        .querySelector<HTMLButtonElement>('#omnimux-chatwoot-facade')
        ?.click()
      expect(document.querySelectorAll('#chatwoot-sdk-script')).toHaveLength(1)
    } finally {
      Object.defineProperty(navigator, 'connection', {
        configurable: true,
        value: originalConnection,
      })
    }
  })
})
