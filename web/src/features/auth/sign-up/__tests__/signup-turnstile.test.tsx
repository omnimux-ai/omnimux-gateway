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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { z } from 'zod'

import * as authApi from '@/features/auth/api'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

import { SignUp } from '../index'

const { status, turnstileMock } = vi.hoisted(() => ({
  status: {
    email_verification: true,
    legal_consent_required: false,
    oauth_register_enabled: false,
    wechat_login: false,
    turnstile_check: true,
    turnstile_site_key: 'site-key-test',
    password_login_encryption_enabled: false,
  } as Record<string, unknown>,
  turnstileMock: {
    mountCount: 0,
    lastSiteKey: '',
    lastTheme: '' as string | undefined,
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
      turnstileMock.lastSiteKey = props.siteKey
      turnstileMock.lastTheme = props.theme
      turnstileMock.onVerify = (token) => callbacksRef.current.onVerify(token)
      turnstileMock.onExpire = () => callbacksRef.current.onExpire?.()
    }, [props.siteKey, props.theme])

    return (
      <div
        data-testid='turnstile-widget'
        data-site-key={props.siteKey}
        data-theme={props.theme ?? ''}
      />
    )
  },
}))

const AUTH_BUNDLE = {
  access_token: 'valid-token',
  token_type: 'Bearer',
  access_expires_at: 9999999999,
  user: { id: 101, username: 'new-user', role: 1 },
  session: {
    sid: 'session-id',
    current: true,
    login_method: 'password',
    ip: '',
    user_agent: '',
    created_at: 1,
    last_active_at: 1,
    expires_at: 9999999999,
  },
} as unknown as AuthBundle

const searchSchema = z.object({ redirect: z.string().optional() })

function renderSignUp(initialEntry = '/sign-up?redirect=%2Finfluencer') {
  const rootRoute = createRootRoute({ component: () => <Outlet /> })
  const authRoute = createRoute({
    getParentRoute: () => rootRoute,
    id: '(auth)',
    component: () => <Outlet />,
  })
  const signUpRoute = createRoute({
    getParentRoute: () => authRoute,
    path: 'sign-up',
    validateSearch: searchSchema,
    component: SignUp,
  })
  const signInRoute = createRoute({
    getParentRoute: () => authRoute,
    path: 'sign-in',
    validateSearch: searchSchema,
    component: () => <p>sign-in page</p>,
  })
  const influencerRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: 'influencer',
    component: () => <p>influencer page</p>,
  })
  const router = createRouter({
    routeTree: rootRoute.addChildren([
      authRoute.addChildren([signUpRoute, signInRoute]),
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

function triggerVerify(token: string) {
  act(() => {
    turnstileMock.onVerify?.(token)
  })
}

function triggerExpire() {
  act(() => {
    turnstileMock.onExpire?.()
  })
}

function getOtpInput(): HTMLInputElement {
  return document.querySelector(
    'input[data-slot="input-otp"]'
  ) as HTMLInputElement
}

async function advanceToStep2(
  user: ReturnType<typeof userEvent.setup>,
  email = 'verify@example.com'
) {
  await user.type(await screen.findByLabelText(/email/i), email)
  await user.type(screen.getByLabelText(/^password$/i), 'ValidPass1234')
  triggerVerify('tok-1')
  const createBtn = screen.getByRole('button', { name: /create account/i })
  await waitFor(() => expect(createBtn).not.toBeDisabled())
  await user.click(createBtn)
  await screen.findByRole('heading', { name: /enter verification code/i })
}

describe('Two-step sign-up with Turnstile', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    if (!document.elementFromPoint) document.elementFromPoint = () => null
    status.email_verification = true
    status.turnstile_check = true
    status.turnstile_site_key = 'site-key-test'
    status.password_login_encryption_enabled = false
    turnstileMock.mountCount = 0
    turnstileMock.lastSiteKey = ''
    turnstileMock.lastTheme = ''
    turnstileMock.onVerify = null
    turnstileMock.onExpire = null
    useAuthStore.getState().auth.reset()
  })

  afterEach(() => {
    cleanup()
    vi.clearAllTimers()
    vi.useRealTimers()
  })

  it('mounts dark Turnstile on step 2, registers with empty turnstile, and auto-signs in with the fresh token', async () => {
    const user = userEvent.setup()
    const sendSpy = vi
      .spyOn(authApi, 'sendEmailVerification')
      .mockResolvedValue({ success: true, message: 'sent' })
    const registerSpy = vi
      .spyOn(authApi, 'register')
      .mockResolvedValue({ success: true, message: 'ok' })
    const loginSpy = vi
      .spyOn(authApi, 'login')
      .mockResolvedValue({ success: true, message: 'ok', data: AUTH_BUNDLE })

    const router = renderSignUp()
    expect(await screen.findByTestId('turnstile-widget')).toHaveAttribute(
      'data-theme',
      'dark'
    )

    await advanceToStep2(user)
    expect(sendSpy).toHaveBeenCalledWith('verify@example.com', 'tok-1')
    expect(turnstileMock.mountCount).toBe(2)

    const widget = screen.getByTestId('turnstile-widget')
    expect(widget).toHaveAttribute('data-site-key', 'site-key-test')
    expect(widget).toHaveAttribute('data-theme', 'dark')

    await user.type(getOtpInput(), '482910')
    const completeBtn = screen.getByRole('button', {
      name: /complete sign-up/i,
    })
    expect(completeBtn).toBeDisabled()
    expect(completeBtn).toHaveAttribute(
      'title',
      'Please wait a moment, human check is initializing...'
    )

    triggerVerify('tok-2')
    await waitFor(() => expect(completeBtn).not.toBeDisabled())
    expect(completeBtn).not.toHaveAttribute('title')
    await user.click(completeBtn)

    await waitFor(() => {
      expect(registerSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          email: 'verify@example.com',
          verification_code: '482910',
          turnstile: '',
        })
      )
      expect(loginSpy).toHaveBeenCalledWith({
        username: 'verify@example.com',
        password: 'ValidPass1234',
        turnstile: 'tok-2',
      })
      expect(router.state.location.pathname).toBe('/influencer')
    })
  })

  it('resends code with step 2 Turnstile token, clears OTP, restarts cooldown, and auto-signs in with refreshed token', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const user = userEvent.setup()
    const sendSpy = vi
      .spyOn(authApi, 'sendEmailVerification')
      .mockResolvedValue({ success: true, message: 'sent' })
    const registerSpy = vi
      .spyOn(authApi, 'register')
      .mockResolvedValue({ success: true, message: 'ok' })
    const loginSpy = vi
      .spyOn(authApi, 'login')
      .mockResolvedValue({ success: true, message: 'ok', data: AUTH_BUNDLE })

    const router = renderSignUp()
    await advanceToStep2(user)
    triggerVerify('tok-2')

    const otpInput = getOtpInput()
    await user.type(otpInput, '123456')

    await act(async () => {
      vi.advanceTimersByTime(31_000)
    })

    const resendBtn = await waitFor(() => {
      const btn = screen.getByRole('button', { name: /resend code/i })
      expect(btn).not.toBeDisabled()
      return btn
    })

    await user.click(resendBtn)
    await waitFor(() => {
      expect(sendSpy).toHaveBeenNthCalledWith(2, 'verify@example.com', 'tok-2')
      expect(otpInput).toHaveValue('')
      expect(
        screen.getByRole('button', { name: /resend \(30s\)/i })
      ).toBeDisabled()
      expect(turnstileMock.mountCount).toBe(3)
    })

    await user.type(otpInput, '654321')
    const completeBtn = screen.getByRole('button', {
      name: /complete sign-up/i,
    })
    expect(completeBtn).toBeDisabled()

    triggerVerify('tok-3')
    await waitFor(() => expect(completeBtn).not.toBeDisabled())
    await user.click(completeBtn)

    await waitFor(() => {
      expect(registerSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          verification_code: '654321',
          turnstile: '',
        })
      )
      expect(loginSpy).toHaveBeenCalledWith({
        username: 'verify@example.com',
        password: 'ValidPass1234',
        turnstile: 'tok-3',
      })
      expect(router.state.location.pathname).toBe('/influencer')
    })
  })

  it('preserves step 2 Turnstile token when OTP verification fails so retry succeeds immediately', async () => {
    const user = userEvent.setup()
    vi.spyOn(authApi, 'sendEmailVerification').mockResolvedValue({
      success: true,
      message: 'sent',
    })
    const registerSpy = vi
      .spyOn(authApi, 'register')
      .mockResolvedValueOnce({
        success: false,
        message: 'Verification code is incorrect or has expired',
      })
      .mockResolvedValueOnce({ success: true, message: 'ok' })
    const loginSpy = vi
      .spyOn(authApi, 'login')
      .mockResolvedValue({ success: true, message: 'ok', data: AUTH_BUNDLE })

    const router = renderSignUp()
    await advanceToStep2(user)
    triggerVerify('tok-2')

    const otpInput = getOtpInput()
    await user.type(otpInput, '000000')
    const completeBtn = screen.getByRole('button', {
      name: /complete sign-up/i,
    })
    await user.click(completeBtn)

    await waitFor(() => {
      expect(registerSpy).toHaveBeenCalledTimes(1)
      expect(turnstileMock.mountCount).toBe(2)
      expect(completeBtn).not.toBeDisabled()
    })

    await user.clear(otpInput)
    await user.type(otpInput, '482910')
    await user.click(completeBtn)

    await waitFor(() => {
      expect(registerSpy).toHaveBeenCalledTimes(2)
      expect(loginSpy).toHaveBeenCalledWith({
        username: 'verify@example.com',
        password: 'ValidPass1234',
        turnstile: 'tok-2',
      })
      expect(router.state.location.pathname).toBe('/influencer')
    })
  })

  it('remounts Turnstile on failed step 1 send, handles step 2 expiry without remounting, and resets on change email', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const user = userEvent.setup()
    const sendSpy = vi
      .spyOn(authApi, 'sendEmailVerification')
      .mockResolvedValueOnce({
        success: false,
        message: 'email blocked',
      })
      .mockResolvedValueOnce({ success: true, message: 'sent' })

    renderSignUp()
    await user.type(await screen.findByLabelText(/email/i), 'retry@example.com')
    await user.type(screen.getByLabelText(/^password$/i), 'ValidPass1234')
    triggerVerify('tok-fail')

    const createBtn = screen.getByRole('button', { name: /create account/i })
    await waitFor(() => expect(createBtn).not.toBeDisabled())
    await user.click(createBtn)

    await waitFor(() => {
      expect(sendSpy).toHaveBeenNthCalledWith(
        1,
        'retry@example.com',
        'tok-fail'
      )
      expect(turnstileMock.mountCount).toBe(2)
      expect(createBtn).toBeDisabled()
    })

    triggerVerify('tok-1')
    await waitFor(() => expect(createBtn).not.toBeDisabled())
    await user.click(createBtn)
    await screen.findByRole('heading', { name: /enter verification code/i })
    expect(sendSpy).toHaveBeenNthCalledWith(2, 'retry@example.com', 'tok-1')
    expect(turnstileMock.mountCount).toBe(3)

    triggerVerify('tok-2')
    await user.type(getOtpInput(), '482910')
    await act(async () => {
      vi.advanceTimersByTime(31_000)
    })

    const completeBtn = screen.getByRole('button', {
      name: /complete sign-up/i,
    })
    const resendBtn = screen.getByRole('button', { name: /resend code/i })
    await waitFor(() => {
      expect(completeBtn).not.toBeDisabled()
      expect(resendBtn).not.toBeDisabled()
    })

    triggerExpire()
    await waitFor(() => {
      expect(turnstileMock.mountCount).toBe(3)
      expect(completeBtn).toBeDisabled()
      expect(resendBtn).toBeDisabled()
      expect(resendBtn).toHaveAttribute(
        'title',
        'Please wait a moment, human check is initializing...'
      )
    })

    await user.click(screen.getByRole('button', { name: /change email/i }))
    await waitFor(() => {
      expect(
        screen.getByRole('heading', { name: /create account/i })
      ).toBeInTheDocument()
      expect(screen.getByLabelText(/email/i)).toHaveValue('retry@example.com')
      expect(screen.getByLabelText(/^password$/i)).toHaveValue('ValidPass1234')
      expect(turnstileMock.mountCount).toBe(4)
    })
  })

  it('passes passwordEncryptionEnabled to auto-login when password login encryption is enabled', async () => {
    status.password_login_encryption_enabled = true
    const user = userEvent.setup()
    vi.spyOn(authApi, 'sendEmailVerification').mockResolvedValue({
      success: true,
      message: 'sent',
    })
    vi.spyOn(authApi, 'register').mockResolvedValue({
      success: true,
      message: 'ok',
    })
    const loginSpy = vi
      .spyOn(authApi, 'login')
      .mockResolvedValue({ success: true, message: 'ok', data: AUTH_BUNDLE })

    renderSignUp()
    await advanceToStep2(user)
    triggerVerify('tok-enc')
    await user.type(getOtpInput(), '482910')
    const completeBtn = screen.getByRole('button', {
      name: /complete sign-up/i,
    })
    await waitFor(() => expect(completeBtn).not.toBeDisabled())
    await user.click(completeBtn)

    await waitFor(() => {
      expect(loginSpy).toHaveBeenCalledWith({
        username: 'verify@example.com',
        password: 'ValidPass1234',
        turnstile: 'tok-enc',
        passwordEncryptionEnabled: true,
      })
    })
  })
})
