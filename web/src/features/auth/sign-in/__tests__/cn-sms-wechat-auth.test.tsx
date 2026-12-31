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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect, useRef } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { z } from 'zod'

import * as authApi from '@/features/auth/api'
import { OAuthCallbackScreen } from '@/features/auth/components/oauth-callback-screen'
import { consumeOAuthLoginRedirect } from '@/features/auth/lib/oauth-callback-mode'
import { SignUp } from '@/features/auth/sign-up'
import { api } from '@/lib/api'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

import { SignIn } from '../index'

const { status, turnstileMock } = vi.hoisted(() => ({
  status: {} as Record<string, unknown>,
  turnstileMock: {
    mountCount: 0,
    onVerify: null as ((token: string) => void) | null,
    onExpire: null as (() => void) | null,
  },
}))

vi.mock('@/hooks/use-status', () => ({ useStatus: () => ({ status }) }))
vi.mock('@/hooks/use-system-config', () => ({
  useSystemConfig: () => ({
    systemName: 'OmniMux',
    systemLogo: '',
    isLoading: false,
  }),
}))

vi.mock('@/components/turnstile', () => ({
  Turnstile: (props: {
    siteKey: string
    theme?: string
    onVerify: (token: string) => void
    onExpire?: () => void
  }) => {
    const callbacksRef = useRef({
      onVerify: props.onVerify,
      onExpire: props.onExpire,
    })
    callbacksRef.current = {
      onVerify: props.onVerify,
      onExpire: props.onExpire,
    }
    useEffect(() => {
      turnstileMock.mountCount += 1
      turnstileMock.onVerify = (token) => callbacksRef.current.onVerify(token)
      turnstileMock.onExpire = () => callbacksRef.current.onExpire?.()
    }, [props.siteKey, props.theme])
    return <div data-testid='turnstile-widget' data-theme={props.theme ?? ''} />
  },
}))

const AUTH_BUNDLE = {
  access_token: 'valid-token',
  token_type: 'Bearer',
  access_expires_at: 9999999999,
  user: { id: 202, username: 'sms_user', role: 1 },
  session: {
    sid: 'session-sms',
    current: true,
    login_method: 'sms',
    ip: '',
    user_agent: '',
    created_at: 1,
    last_active_at: 1,
    expires_at: 9999999999,
  },
} as unknown as AuthBundle

const searchSchema = z.object({ redirect: z.string().optional() })

function renderAuthRoute(initialEntry: string) {
  const rootRoute = createRootRoute({ component: () => <Outlet /> })
  const authRoute = createRoute({
    getParentRoute: () => rootRoute,
    id: '(auth)',
    component: () => <Outlet />,
  })
  const signInRoute = createRoute({
    getParentRoute: () => authRoute,
    path: 'sign-in',
    validateSearch: searchSchema,
    component: SignIn,
  })
  const signUpRoute = createRoute({
    getParentRoute: () => authRoute,
    path: 'sign-up',
    validateSearch: searchSchema,
    component: SignUp,
  })
  const forgotRoute = createRoute({
    getParentRoute: () => authRoute,
    path: 'forgot-password',
    component: () => <p>forgot password page</p>,
  })
  const influencerRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: 'influencer',
    component: () => <p>influencer page</p>,
  })
  const router = createRouter({
    routeTree: rootRoute.addChildren([
      authRoute.addChildren([signInRoute, signUpRoute, forgotRoute]),
      influencerRoute,
    ]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

function setStatus(next: Record<string, unknown>) {
  for (const key of Object.keys(status)) {
    delete status[key]
  }
  Object.assign(status, next)
}

function triggerVerify(token: string) {
  act(() => {
    turnstileMock.onVerify?.(token)
  })
}

describe('CN SMS + WeChat Open web authentication', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    setStatus({
      password_login_enabled: false,
      password_register_enabled: false,
      register_enabled: true,
      oauth_register_enabled: true,
      sms_auth_enabled: true,
      sms_turnstile_required: false,
      wechat_open_web_enabled: true,
      wechat_login: false,
      turnstile_check: false,
      turnstile_site_key: '',
      legal_consent_required: false,
    })
    turnstileMock.mountCount = 0
    turnstileMock.onVerify = null
    turnstileMock.onExpire = null
    useAuthStore.getState().auth.reset()
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders only SMS and WeChat on /sign-in in unified passwordless mode and completes login', async () => {
    const user = userEvent.setup()
    const sendSpy = vi.spyOn(authApi, 'sendSmsAuthCode').mockResolvedValue({
      success: true,
      message: '',
      data: { challenge_token: 'chal-1', expires_in: 300, cooldown: 60 },
    })
    const verifySpy = vi
      .spyOn(authApi, 'verifySmsAuthLogin')
      .mockResolvedValue({ success: true, message: '', data: AUTH_BUNDLE })

    const router = renderAuthRoute('/sign-in?redirect=%2Finfluencer')

    expect(
      await screen.findByRole('heading', { name: /sign in or sign up/i })
    ).toBeInTheDocument()
    expect(screen.queryByLabelText(/email/i)).not.toBeInTheDocument()
    expect(screen.queryByLabelText(/password/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/forgot password/i)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: /^sign up$/i })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /continue with wechat/i })
    ).toBeInTheDocument()

    // Invalid phone surfaces inline field error without hitting API.
    const phoneInput = screen.getByLabelText(/phone number/i)
    await user.type(phoneInput, '12345')
    await user.click(screen.getByRole('button', { name: /get code/i }))
    expect(
      await screen.findByText(/please enter a valid 11-digit phone number/i)
    ).toBeInTheDocument()
    expect(sendSpy).not.toHaveBeenCalled()

    await user.clear(phoneInput)
    await user.type(phoneInput, '13800138000')
    await user.click(screen.getByRole('button', { name: /get code/i }))

    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledWith({
        phone: '13800138000',
        intent: 'login',
        client_type: 'web',
        turnstile_token: '',
      })
      expect(screen.getByRole('button', { name: '60s' })).toBeDisabled()
    })

    await user.type(screen.getByLabelText(/verification code/i), '482910')
    await user.click(
      screen.getByRole('button', { name: /sign in or sign up/i })
    )

    await waitFor(() => {
      expect(verifySpy).toHaveBeenCalledWith({
        phone: '13800138000',
        challenge_token: 'chal-1',
        code: '482910',
        client_type: 'web',
      })
      expect(router.state.location.pathname).toBe('/influencer')
    })
  })

  it('invalidates challenge_token when phone changes after sending SMS code', async () => {
    const user = userEvent.setup()
    vi.spyOn(authApi, 'sendSmsAuthCode').mockResolvedValue({
      success: true,
      message: '',
      data: { challenge_token: 'chal-orig', expires_in: 300, cooldown: 60 },
    })
    const verifySpy = vi.spyOn(authApi, 'verifySmsAuthLogin')
    const toastError = vi.spyOn(toast, 'error')

    renderAuthRoute('/sign-in')
    const phoneInput = await screen.findByLabelText(/phone number/i)
    await user.type(phoneInput, '13800138000')
    await user.click(screen.getByRole('button', { name: /get code/i }))
    await waitFor(() =>
      expect(screen.getByRole('button', { name: '60s' })).toBeDisabled()
    )

    // Modify phone after requesting code -> stale challenge must be dropped.
    await user.clear(phoneInput)
    await user.type(phoneInput, '13900139000')
    await user.type(screen.getByLabelText(/verification code/i), '123456')
    await user.click(
      screen.getByRole('button', { name: /sign in or sign up/i })
    )

    expect(verifySpy).not.toHaveBeenCalled()
    expect(toastError).toHaveBeenCalledWith(
      'Please request a verification code first'
    )
  })

  it('enforces single-use Turnstile token when sms_turnstile_required is true', async () => {
    setStatus({
      password_login_enabled: false,
      password_register_enabled: false,
      register_enabled: true,
      oauth_register_enabled: true,
      sms_auth_enabled: true,
      sms_turnstile_required: true,
      wechat_open_web_enabled: false,
      turnstile_check: true,
      turnstile_site_key: 'site-key-sms',
      legal_consent_required: false,
    })
    const user = userEvent.setup()
    const sendSpy = vi.spyOn(authApi, 'sendSmsAuthCode').mockResolvedValue({
      success: true,
      message: '',
      data: { challenge_token: 'chal-ts', expires_in: 300, cooldown: 60 },
    })

    renderAuthRoute('/sign-in')
    expect(await screen.findByTestId('turnstile-widget')).toHaveAttribute(
      'data-theme',
      'dark'
    )
    expect(turnstileMock.mountCount).toBe(1)

    await user.type(screen.getByLabelText(/phone number/i), '13800138000')
    await user.click(screen.getByRole('button', { name: /get code/i }))
    expect(sendSpy).not.toHaveBeenCalled()

    triggerVerify('tok-sms-1')
    await user.click(screen.getByRole('button', { name: /get code/i }))

    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledWith({
        phone: '13800138000',
        intent: 'login',
        client_type: 'web',
        turnstile_token: 'tok-sms-1',
      })
      expect(turnstileMock.mountCount).toBe(2)
    })
  })

  it('starts WeChat Open web QR flow after resetting session and rejects non-https URLs', async () => {
    const user = userEvent.setup()
    const postSpy = vi.spyOn(api, 'post').mockImplementation(async (url) => {
      if (url === '/api/user/auth/logout') return { data: { success: true } }
      if (url === '/api/user/auth/wechat-open/web/start') {
        return {
          data: {
            success: true,
            data: {
              state: 'wx-state-123',
              authorization_url:
                'https://open.weixin.qq.com/connect/qrconnect?appid=wx123&state=wx-state-123',
              expires_at: 9999999999,
            },
          },
        }
      }
      throw new Error(`Unexpected POST ${url}`)
    })
    const openSpy = vi.spyOn(window, 'open').mockReturnValue(null)

    renderAuthRoute('/sign-in?redirect=%2Finfluencer')
    await user.click(
      await screen.findByRole('button', { name: /continue with wechat/i })
    )

    await waitFor(() => {
      expect(postSpy.mock.calls.map(([url]) => url)).toEqual([
        '/api/user/auth/logout',
        '/api/user/auth/wechat-open/web/start',
      ])
      expect(consumeOAuthLoginRedirect('wx-state-123')).toBe('/influencer')
      expect(openSpy).toHaveBeenCalledWith(
        'https://open.weixin.qq.com/connect/qrconnect?appid=wx123&state=wx-state-123',
        '_self'
      )
    })

    openSpy.mockClear()
    for (const badUrl of [
      'javascript:alert(1)',
      'http://open.weixin.qq.com/connect/qrconnect?appid=wx123&state=wx-bad',
      'https://evil.example/connect/qrconnect?appid=wx123&state=wx-bad',
    ]) {
      postSpy.mockClear()
      postSpy.mockImplementationOnce(async (url) => {
        expect(url).toBe('/api/user/auth/wechat-open/web/start')
        return {
          data: {
            success: true,
            data: {
              state: 'wx-bad',
              authorization_url: badUrl,
              expires_at: 9999999999,
            },
          },
        }
      })
      await expect(authApi.startWeChatOpenWebAuth()).rejects.toThrow(
        'Failed to start WeChat login'
      )
      expect(postSpy).toHaveBeenCalledTimes(1)
      expect(openSpy).not.toHaveBeenCalled()
    }
  })

  it('hides email/password fields and switch link on /sign-up in unified passwordless mode', async () => {
    renderAuthRoute('/sign-up?redirect=%2Finfluencer')

    expect(
      await screen.findByRole('heading', { name: /sign in or sign up/i })
    ).toBeInTheDocument()
    expect(screen.getByLabelText(/phone number/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/verification code/i)).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /continue with wechat/i })
    ).toBeInTheDocument()
    expect(screen.queryByLabelText(/email/i)).not.toBeInTheDocument()
    expect(screen.queryByLabelText(/password/i)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: /^sign in$/i })
    ).not.toBeInTheDocument()
  })

  it('defaults hybrid admin mode /sign-in to password while toggling to SMS and hiding email on /sign-up', async () => {
    setStatus({
      password_login_enabled: true,
      password_register_enabled: false,
      register_enabled: true,
      oauth_register_enabled: true,
      sms_auth_enabled: true,
      sms_turnstile_required: false,
      wechat_open_web_enabled: true,
      turnstile_check: false,
      legal_consent_required: false,
    })
    const user = userEvent.setup()

    renderAuthRoute('/sign-in')
    expect(
      await screen.findByLabelText(/email or username/i)
    ).toBeInTheDocument()
    expect(screen.getByLabelText(/^password$/i)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /sign in with sms/i }))
    expect(await screen.findByLabelText(/phone number/i)).toBeInTheDocument()

    await user.click(
      screen.getByRole('button', { name: /sign in with password/i })
    )
    expect(
      await screen.findByLabelText(/email or username/i)
    ).toBeInTheDocument()

    cleanup()
    renderAuthRoute('/sign-up')
    expect(await screen.findByLabelText(/phone number/i)).toBeInTheDocument()
    expect(screen.queryByLabelText(/email/i)).not.toBeInTheDocument()
    expect(screen.queryByLabelText(/^password$/i)).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: /^sign in$/i })).toBeInTheDocument()
  })

  it('keeps overseas password sign-in unchanged when SMS and WeChat Open are disabled', async () => {
    setStatus({
      password_login_enabled: true,
      password_register_enabled: true,
      register_enabled: true,
      oauth_register_enabled: true,
      sms_auth_enabled: false,
      wechat_open_web_enabled: false,
      wechat_login: false,
      turnstile_check: false,
      legal_consent_required: false,
    })

    renderAuthRoute('/sign-in')
    expect(
      await screen.findByRole('heading', { name: /^sign in$/i })
    ).toBeInTheDocument()
    expect(screen.getByLabelText(/email or username/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/^password$/i)).toBeInTheDocument()
    expect(screen.getByText(/forgot password/i)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /^sign up$/i })).toBeInTheDocument()
    expect(screen.queryByLabelText(/phone number/i)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /continue with wechat/i })
    ).not.toBeInTheDocument()
  })

  it('renders WeChat branding on OAuthCallbackScreen for wechat-open', async () => {
    const rootRoute = createRootRoute({
      component: () => (
        <OAuthCallbackScreen provider='wechat-open' mode='login' />
      ),
    })
    const router = createRouter({
      routeTree: rootRoute,
      history: createMemoryHistory({ initialEntries: ['/oauth/wechat-open'] }),
    })
    render(<RouterProvider router={router} />)
    expect(
      await screen.findByText(/signing you in with wechat/i)
    ).toBeInTheDocument()
  })
})
