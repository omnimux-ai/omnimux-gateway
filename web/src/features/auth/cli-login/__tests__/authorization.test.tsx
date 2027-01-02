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
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, AxiosHeaders } from 'axios'
import i18next from 'i18next'
import { StrictMode } from 'react'
import { Toaster, toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { markServerErrorHandled } from '@/lib/handle-server-error'
import { api } from '@/lib/http-client'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { CliLogin } from '..'

const bundle: AuthBundle = {
  access_token: 'local-test-token',
  token_type: 'Bearer',
  access_expires_at: 9999999999,
  user: { id: 901, username: 'local-account', role: 1 },
  session: {
    sid: 'local-session',
    current: true,
    login_method: 'password',
    ip: '',
    user_agent: '',
    created_at: 1,
    last_active_at: 1,
    expires_at: 9999999999,
  },
}

function grantResponse(userCode = 'ABCD-EFGH') {
  return {
    data: {
      success: true,
      data: {
        verification_scope: 'cli.device.approve',
        verification_context: {
          device_flow_id: 41,
          user_code: userCode.replace('-', ''),
          client_name: 'omnimux-cli',
          scopes: ['profile:read'],
          expires_at: 9999999999,
        },
      },
    },
  }
}

function proofResponse() {
  return {
    data: {
      success: true,
      data: {
        proof_token: 'local-one-use-proof',
        scope: 'cli.device.approve',
        method: 'password',
        expires_at: 9999999999,
      },
    },
  }
}

function appGrantResponse(
  userCode = 'ABCD-EFGH',
  clientName = '星镜拍 iOS/Android App'
) {
  return {
    data: {
      success: true,
      data: {
        verification_scope: 'cli.device.approve',
        verification_context: {
          device_flow_id: 42,
          user_code: userCode.replace('-', ''),
          client_name: clientName,
          scopes: ['profile:read', 'influencer_admin:write'],
          expires_at: 9999999999,
        },
      },
    },
  }
}

const PENDING_AUTO_APPROVE_KEY = 'omnimux:cli-login:pending-auto-approve'

function renderAuthorization(
  initialEntry = '/cli/login?user_code=ABCD-EFGH',
  options?: { strictMode?: boolean }
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const root = createRootRoute({ component: Outlet })
  const cli = createRoute({
    getParentRoute: () => root,
    path: '/cli/login',
    validateSearch: (search: Record<string, unknown>) => ({
      user_code:
        typeof search.user_code === 'string' ? search.user_code : undefined,
    }),
    component: CliLogin,
  })
  const signIn = createRoute({
    getParentRoute: () => root,
    path: '/sign-in',
    component: () => <p>Sign-in destination</p>,
  })
  const signUp = createRoute({
    getParentRoute: () => root,
    path: '/sign-up',
    component: () => <p>Sign-up destination</p>,
  })
  const dashboard = createRoute({
    getParentRoute: () => root,
    path: '/dashboard',
    component: () => <p>Dashboard destination</p>,
  })
  const router = createRouter({
    routeTree: root.addChildren([cli, signIn, signUp, dashboard]),
    history: createMemoryHistory({
      initialEntries: [initialEntry],
    }),
  })
  const tree = (
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
      <Toaster />
    </QueryClientProvider>
  )
  const view = render(
    options?.strictMode ? <StrictMode>{tree}</StrictMode> : tree
  )
  return { ...view, router, client }
}

async function openVerification(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole('button', { name: 'Authorize CLI' }))
  return screen.findByLabelText('Password', { selector: 'input' })
}

async function submitPassword(user: ReturnType<typeof userEvent.setup>) {
  await user.type(
    await screen.findByLabelText('Password', { selector: 'input' }),
    'local-password'
  )
  await user.click(screen.getByRole('button', { name: 'Verify' }))
}

function holdVerification() {
  let resolve!: (value: ReturnType<typeof proofResponse>) => void
  const promise = new Promise<ReturnType<typeof proofResponse>>((finish) => {
    resolve = finish
  })
  vi.mocked(api.post).mockImplementation(async (url) => {
    if (url === '/api/user/device/code') return grantResponse()
    if (url === '/api/verify') return promise
    return { data: { success: true } }
  })
  return { promise, resolve }
}

const originalClosedDescriptor = Object.getOwnPropertyDescriptor(
  window,
  'closed'
)

function setWindowClosed(closed: boolean) {
  Object.defineProperty(window, 'closed', {
    configurable: true,
    get: () => closed,
  })
}

async function approveUpToVerifySubmit() {
  const user = userEvent.setup()
  const view = renderAuthorization()
  await openVerification(user)
  await user.type(
    await screen.findByLabelText('Password', { selector: 'input' }),
    'local-password'
  )
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  fireEvent.click(screen.getByRole('button', { name: 'Verify' }))
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1)
  })
  expect(screen.getByText('CLI authorized')).toBeVisible()
  return view
}

beforeEach(() => {
  useAuthStore.getState().auth.setBundle(structuredClone(bundle))
  useSystemConfigStore.getState().setLoading(false)
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(window, 'close').mockImplementation(() => {})
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url !== '/api/verify/methods') throw new Error(`Unexpected GET ${url}`)
    return {
      data: {
        success: true,
        data: {
          scope: 'cli.device.approve',
          methods: [{ method: 'password', available: true }],
          oauth_providers: [],
          password_encryption_enabled: false,
        },
      },
    }
  })
  vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return grantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/verify') return proofResponse()
    if (url === '/api/user/device/approve' || url === '/api/user/device/deny') {
      return { data: { success: true } }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
})

afterEach(async () => {
  vi.useRealTimers()
  if (originalClosedDescriptor) {
    Object.defineProperty(window, 'closed', originalClosedDescriptor)
  } else {
    Reflect.deleteProperty(window, 'closed')
  }
  await i18next.changeLanguage('en')
  window.sessionStorage.clear()
  cleanup()
  useAuthStore.getState().auth.reset()
  toast.dismiss()
  vi.restoreAllMocks()
})

it('cancelling native verification sends no approval and allows a new attempt', async () => {
  renderAuthorization()
  const user = userEvent.setup()
  await openVerification(user)
  expect(
    await screen.findByRole('dialog', { name: 'Security verification' })
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(
        ([url]) => url === '/api/verify' || url === '/api/user/device/approve'
      )
  ).toHaveLength(0)
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeEnabled()
})

it('valid verification approves the entered code with one proof and shows success', async () => {
  renderAuthorization()
  const user = userEvent.setup()
  await openVerification(user)
  await submitPassword(user)
  expect(await screen.findByText('CLI authorized')).toBeVisible()
  expect(api.post).toHaveBeenCalledWith(
    '/api/verify',
    {
      method: 'password',
      password: 'local-password',
      scope: 'cli.device.approve',
      context: grantResponse().data.data.verification_context,
    },
    expect.anything()
  )
  expect(api.post).toHaveBeenCalledWith(
    '/api/user/device/approve',
    { user_code: 'ABCD-EFGH' },
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'local-one-use-proof' },
    })
  )
})

it('denying a code requires no verification and shows that no credentials were issued', async () => {
  renderAuthorization()
  await userEvent.click(await screen.findByRole('button', { name: 'Deny' }))
  expect(
    await screen.findByText('No credentials were issued to the CLI.')
  ).toBeVisible()
  expect(api.get).not.toHaveBeenCalled()
  expect(api.post).toHaveBeenCalledWith(
    '/api/user/device/deny',
    { user_code: 'ABCD-EFGH' },
    expect.not.objectContaining({ headers: expect.anything() })
  )
  expect(api.post).not.toHaveBeenCalledWith(
    '/api/user/device/approve',
    expect.anything(),
    expect.anything()
  )
})

it('duplicate authorization clicks open one verification and send one approval', async () => {
  renderAuthorization()
  const user = userEvent.setup()
  await user.dblClick(
    await screen.findByRole('button', { name: 'Authorize CLI' })
  )
  await screen.findByLabelText('Password', { selector: 'input' })
  expect(api.get).toHaveBeenCalledTimes(1)
  await submitPassword(user)
  await screen.findByText('CLI authorized')
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/device/approve')
  ).toHaveLength(1)
})

it('the code stays locked during verification and a new code requires a fresh attempt', async () => {
  renderAuthorization()
  const user = userEvent.setup()
  await openVerification(user)
  expect(
    screen.getByRole('button', { name: 'Edit', hidden: true })
  ).toBeDisabled()
  expect(screen.getByTestId('cli-device-code')).toHaveTextContent('ABCD-EFGH')
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  await user.click(screen.getByRole('button', { name: 'Edit' }))
  const input = screen.getByPlaceholderText('XXXX-XXXX')
  await user.clear(input)
  await user.type(input, 'JKLM-NOPQ')
  await openVerification(user)
  await submitPassword(user)
  await screen.findByText('CLI authorized')
  expect(api.post).toHaveBeenCalledWith(
    '/api/user/device/approve',
    { user_code: 'JKLM-NOPQ' },
    expect.anything()
  )
})

it.each(['account', 'session', 'route-code', 'unmount', 'cancel'] as const)(
  '%s change during pending verification ignores the late proof and sends no approval',
  async (change) => {
    const pending = holdVerification()
    const view = renderAuthorization()
    const user = userEvent.setup()
    await openVerification(user)
    await submitPassword(user)
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith(
        '/api/verify',
        expect.anything(),
        expect.anything()
      )
    )
    if (change === 'cancel') {
      await user.click(screen.getByRole('button', { name: 'Cancel' }))
    } else {
      await act(async () => {
        if (change === 'account') {
          useAuthStore
            .getState()
            .auth.setUser({ id: 902, username: 'other-account', role: 1 })
        }
        if (change === 'session') {
          useAuthStore.getState().auth.setBundle({
            ...bundle,
            session: { ...bundle.session, sid: 'other-session' },
          })
        }
        if (change === 'route-code') {
          await view.router.navigate({
            to: '/cli/login',
            search: { user_code: 'JKLM-NOPQ' },
          })
        }
        if (change === 'unmount') view.unmount()
      })
    }
    await act(async () => {
      pending.resolve(proofResponse())
      await pending.promise
    })
    expect(
      vi
        .mocked(api.post)
        .mock.calls.filter(([url]) => url === '/api/user/device/approve')
    ).toHaveLength(0)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByText('CLI authorized')).not.toBeInTheDocument()
  }
)

it('a rejected approval keeps the page retryable and never reports success', async () => {
  vi.mocked(api.post).mockImplementation(async (url) => {
    if (url === '/api/user/device/code') return grantResponse()
    if (url === '/api/verify') return proofResponse()
    return { data: { success: false, message: 'Invalid or expired code' } }
  })
  renderAuthorization()
  const user = userEvent.setup()
  await openVerification(user)
  await submitPassword(user)
  expect(await screen.findByText('Invalid or expired code')).toBeVisible()
  expect(screen.queryByText('CLI authorized')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeEnabled()
})

it('signed-out authorization discloses client and admin scope before keeping redirect and arming auto-approve intent', async () => {
  useAuthStore.getState().auth.reset()
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return appGrantResponse((body as { user_code: string }).user_code)
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  const { router } = renderAuthorization()
  expect(await screen.findByText('星镜拍 iOS/Android App')).toBeVisible()
  expect(
    screen.getByText('Includes template publish admin permission')
  ).toBeVisible()
  expect(screen.getByText('Manage API keys and files for 30 days')).toBeVisible()
  await userEvent.click(
    screen.getByRole('button', { name: 'Sign in and authorize' })
  )
  expect(await screen.findByText('Sign-in destination')).toBeVisible()
  expect(router.state.location.search).toEqual({
    redirect: '/cli/login?user_code=ABCD-EFGH',
  })
  const stored = JSON.parse(
    window.sessionStorage.getItem(PENDING_AUTO_APPROVE_KEY) ?? '{}'
  ) as { userCode?: string; createdAt?: number }
  expect(stored.userCode).toBe('ABCDEFGH')
  expect(typeof stored.createdAt).toBe('number')
  expect(router.history.length).toBe(1)
  expect(
    vi
      .mocked(api.post)
      .mock.calls.every(([url]) => url === '/api/user/device/code')
  ).toBe(true)
})

it('signed-out authorization falls back to manual sign-in without arming auto-approve when grant lookup fails', async () => {
  useAuthStore.getState().auth.reset()
  vi.mocked(api.post).mockResolvedValue({
    data: { success: false, message: 'invalid or expired user code' },
  })
  const { router } = renderAuthorization()
  const btn = await screen.findByRole('button', { name: 'Sign in to continue' })
  await waitFor(() => {
    expect(api.post).toHaveBeenCalledWith(
      '/api/user/device/code',
      { user_code: 'ABCDEFGH' },
      expect.anything()
    )
  })
  expect(
    screen.queryByRole('button', { name: 'Sign in and authorize' })
  ).not.toBeInTheDocument()
  await userEvent.click(btn)
  expect(await screen.findByText('Sign-in destination')).toBeVisible()
  expect(router.state.location.search).toEqual({
    redirect: '/cli/login?user_code=ABCD-EFGH',
  })
  expect(window.sessionStorage.getItem(PENDING_AUTO_APPROVE_KEY)).toBeNull()
})

it('signed-out authorization offers sign-up keeping the device code redirect without arming auto-approve', async () => {
  useAuthStore.getState().auth.reset()
  window.sessionStorage.setItem(
    PENDING_AUTO_APPROVE_KEY,
    JSON.stringify({ userCode: 'ABCDEFGH', createdAt: Date.now() })
  )
  const { router } = renderAuthorization()
  await userEvent.click(
    await screen.findByRole('link', { name: 'Sign up and authorize' })
  )
  expect(await screen.findByText('Sign-up destination')).toBeVisible()
  expect(router.state.location.search).toEqual({
    redirect: '/cli/login?user_code=ABCD-EFGH',
  })
  expect(window.sessionStorage.getItem(PENDING_AUTO_APPROVE_KEY)).toBeNull()
  expect(router.history.length).toBe(1)
  expect(
    vi
      .mocked(api.post)
      .mock.calls.every(([url]) => url === '/api/user/device/code')
  ).toBe(true)
})

it('shows the requesting device, account, code and collapses scopes behind a toggle before approval', async () => {
  renderAuthorization()
  const user = userEvent.setup()
  expect(await screen.findByText('omnimux-cli')).toBeVisible()
  expect(screen.getByText('local-account')).toBeVisible()
  expect(screen.getByTestId('cli-device-code')).toHaveTextContent('ABCD-EFGH')
  expect(
    screen.getByText('Only confirm if you started this in your terminal')
  ).toBeVisible()
  expect(screen.queryByText('profile:read')).not.toBeInTheDocument()
  const toggle = screen.getByRole('button', { name: 'View 1 permissions' })
  expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await user.click(toggle)
  expect(toggle).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText('profile:read')).toBeVisible()
  expect(api.post).not.toHaveBeenCalledWith(
    '/api/user/device/approve',
    expect.anything(),
    expect.anything()
  )
})

it('the authorization page discloses creation, owned history, and account credit consumption before approval', async () => {
  renderAuthorization()
  expect(
    await screen.findByText(
      'Generate and read creations (uses account credits)'
    )
  ).toBeVisible()
  expect(
    screen.getByText(
      'Manage API keys and files for 30 days (replaces prior CLI token)'
    )
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeEnabled()
  expect(api.post).not.toHaveBeenCalledWith(
    '/api/user/device/approve',
    expect.anything(),
    expect.anything()
  )
  expect(api.post).not.toHaveBeenCalledWith(
    '/api/verify',
    expect.anything(),
    expect.anything()
  )
})

it('manual code entry without query parameter auto-formats input and enables authorization', async () => {
  renderAuthorization('/cli/login')
  const user = userEvent.setup()
  const authorizeBtn = await screen.findByRole('button', {
    name: 'Authorize CLI',
  })
  expect(authorizeBtn).toBeDisabled()
  const input = screen.getByPlaceholderText('XXXX-XXXX')
  await user.type(input, 'jklmnopq')
  expect(input).toHaveValue('JKLM-NOPQ')
  expect(authorizeBtn).toBeEnabled()
  expect(await screen.findByText('omnimux-cli')).toBeVisible()
})

it('opens edit mode for an incomplete prefilled user_code and resets state when entering another code after denial', async () => {
  renderAuthorization('/cli/login?user_code=ABC')
  const user = userEvent.setup()
  const editInput = await screen.findByLabelText('Device code')
  expect(editInput).toHaveValue('ABC')
  const authorizeBtn = screen.getByRole('button', { name: 'Authorize CLI' })
  expect(authorizeBtn).toBeDisabled()

  await user.type(editInput, 'DEFGH')
  expect(editInput).toHaveValue('ABCD-EFGH')
  expect(authorizeBtn).toBeEnabled()

  await user.click(screen.getByRole('button', { name: 'Deny' }))
  expect(await screen.findByText('Authorization denied')).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'Enter another code' }))
  const clearedInput = await screen.findByLabelText('Device code')
  expect(clearedInput).toHaveValue('')
  expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Deny' })).toBeDisabled()
})

it.each(['grant', 'approval'] as const)(
  'localizes a failed %s response with source parameters and does not approve the device',
  async (stage) => {
    const key = 'Device code expires in {{minutes}} minutes'
    i18next.addResourceBundle('vi', 'translation', {
      [key]: 'Mã thiết bị hết hạn sau {{minutes}} phút',
    })
    await i18next.changeLanguage('vi')
    const notify = vi.spyOn(toast, 'error')
    const success = vi.spyOn(toast, 'success')
    const failure = {
      data: {
        success: false,
        message: 'Device code expires in 4 minutes',
        message_key: key,
        message_params: { minutes: 4 },
      },
    }
    vi.mocked(api.post).mockImplementation(async (url) => {
      if (url === '/api/user/device/code') {
        return stage === 'grant' ? failure : grantResponse()
      }
      if (url === '/api/verify') return proofResponse()
      return failure
    })
    renderAuthorization()
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'Authorize CLI' })
    )
    if (stage === 'approval') await submitPassword(user)

    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith('Mã thiết bị hết hạn sau 4 phút')
    })
    expect(success).not.toHaveBeenCalled()
    expect(screen.queryByText('CLI authorized')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeEnabled()
    if (stage === 'grant') {
      expect(
        vi
          .mocked(api.post)
          .mock.calls.map(([url]) => url)
          .every((url) => url === '/api/user/device/code')
      ).toBe(true)
    }
  }
)

it('auto-closes 800ms after approval without toast or dashboard CTA when the browser closes the window', async () => {
  const successToast = vi.spyOn(toast, 'success')
  setWindowClosed(false)
  vi.mocked(window.close).mockImplementation(() => {
    setWindowClosed(true)
  })

  await approveUpToVerifySubmit()
  expect(screen.getByText('Closing this page...')).toBeVisible()
  expect(screen.queryByText('Go to dashboard')).not.toBeInTheDocument()
  expect(successToast).not.toHaveBeenCalled()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(798)
  })
  expect(window.close).not.toHaveBeenCalled()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(2)
  })
  expect(window.close).toHaveBeenCalledTimes(1)

  await act(async () => {
    await vi.advanceTimersByTimeAsync(500)
  })
  expect(screen.getByText('Closing this page...')).toBeVisible()
  expect(screen.queryByText('Go to dashboard')).not.toBeInTheDocument()
})

it('falls back to manual close instructions and secondary dashboard link when window.close is blocked', async () => {
  setWindowClosed(false)

  await approveUpToVerifySubmit()
  await act(async () => {
    await vi.advanceTimersByTimeAsync(800)
  })
  expect(window.close).toHaveBeenCalledTimes(1)
  expect(screen.getByText('Closing this page...')).toBeVisible()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(299)
  })
  expect(screen.getByText('Closing this page...')).toBeVisible()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(1)
  })
  expect(
    screen.getByText(
      'Could not close automatically. Close this page and return to your terminal.'
    )
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Go to dashboard' })
  ).toHaveAttribute('href', '/dashboard')
})

it('immediately falls back to manual instructions if window.close throws', async () => {
  vi.mocked(window.close).mockImplementation(() => {
    throw new Error('blocked')
  })

  await approveUpToVerifySubmit()
  await act(async () => {
    await vi.advanceTimersByTimeAsync(800)
  })
  expect(
    screen.getByText(
      'Could not close automatically. Close this page and return to your terminal.'
    )
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Go to dashboard' })).toBeVisible()
})

it('cancels the pending auto-close timer if unmounted before 800ms', async () => {
  const view = await approveUpToVerifySubmit()
  view.unmount()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(1200)
  })
  expect(window.close).not.toHaveBeenCalled()
})

it('does not attempt to close the window after denying authorization', async () => {
  renderAuthorization()
  await userEvent.click(await screen.findByRole('button', { name: 'Deny' }))
  expect(
    await screen.findByText('No credentials were issued to the CLI.')
  ).toBeVisible()

  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1200)
  })
  expect(window.close).not.toHaveBeenCalled()
})

it('switch account signs out the server session, clears auth state, and keeps the device code in the sign-in redirect', async () => {
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return grantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/user/auth/logout') {
      return { data: { success: true, message: '' } }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  const { router } = renderAuthorization('/cli/login?user_code=ABCD-EFGH')
  await userEvent.click(
    await screen.findByRole('button', { name: 'Switch account' })
  )
  expect(await screen.findByText('Sign-in destination')).toBeVisible()
  expect(api.post).toHaveBeenCalledWith(
    '/api/user/auth/logout',
    undefined,
    expect.objectContaining({
      headers: { 'X-Auth-Session': 'local-session' },
      skipAuthRefresh: true,
      skipErrorHandler: true,
    })
  )
  expect(useAuthStore.getState().auth.user).toBeNull()
  expect(useAuthStore.getState().auth.session).toBeNull()
  expect(router.state.location.search).toEqual({
    redirect: '/cli/login?user_code=ABCD-EFGH',
  })
  expect(router.history.length).toBe(1)
})

it('switch account works with an empty or incomplete device code and preserves the code in redirect', async () => {
  vi.mocked(api.post).mockImplementation(async (url) => {
    if (url === '/api/user/auth/logout') {
      return { data: { success: true, message: '' } }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  const emptyView = renderAuthorization('/cli/login')
  const switchButton = await screen.findByRole('button', {
    name: 'Switch account',
  })
  expect(switchButton).toBeEnabled()
  await userEvent.click(switchButton)
  expect(await screen.findByText('Sign-in destination')).toBeVisible()
  expect(emptyView.router.state.location.search).toEqual({
    redirect: '/cli/login',
  })

  cleanup()
  useAuthStore.getState().auth.setBundle(structuredClone(bundle))
  const partialView = renderAuthorization('/cli/login?user_code=ABC')
  await userEvent.click(
    await screen.findByRole('button', { name: 'Switch account' })
  )
  expect(await screen.findByText('Sign-in destination')).toBeVisible()
  expect(partialView.router.state.location.search).toEqual({
    redirect: '/cli/login?user_code=ABC',
  })
})

it('failed logout during switch account keeps the user signed in and retryable', async () => {
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return grantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/user/auth/logout') {
      return { data: { success: false, message: 'Failed to sign out session' } }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  const { router } = renderAuthorization('/cli/login?user_code=ABCD-EFGH')
  await userEvent.click(
    await screen.findByRole('button', { name: 'Switch account' })
  )
  expect(await screen.findByText('Failed to sign out session')).toBeVisible()
  expect(router.state.location.pathname).toBe('/cli/login')
  expect(useAuthStore.getState().auth.user?.id).toBe(bundle.user.id)
  expect(screen.getByRole('button', { name: 'Switch account' })).toBeEnabled()
  expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeEnabled()
})

it('rejected logout request keeps the user signed in and retryable', async () => {
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return grantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/user/auth/logout') {
      throw new Error('network down')
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  const { router } = renderAuthorization('/cli/login?user_code=ABCD-EFGH')
  await userEvent.click(
    await screen.findByRole('button', { name: 'Switch account' })
  )
  expect(await screen.findByText('network down')).toBeVisible()
  expect(router.state.location.pathname).toBe('/cli/login')
  expect(useAuthStore.getState().auth.user?.id).toBe(bundle.user.id)
  expect(screen.getByRole('button', { name: 'Switch account' })).toBeEnabled()
})

it('duplicate same-tick switch account clicks and concurrent deny send only one logout', async () => {
  let resolveLogout!: (value: { data: { success: boolean } }) => void
  const logoutPromise = new Promise<{ data: { success: boolean } }>(
    (resolve) => {
      resolveLogout = resolve
    }
  )
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return grantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/user/auth/logout') {
      return logoutPromise
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  renderAuthorization('/cli/login?user_code=ABCD-EFGH')
  const switchButton = await screen.findByRole('button', {
    name: 'Switch account',
  })
  const denyButton = screen.getByRole('button', { name: 'Deny' })
  await act(async () => {
    switchButton.click()
    switchButton.click()
    denyButton.click()
  })
  expect(
    await screen.findByRole('button', { name: 'Switching account...' })
  ).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Deny' })).toBeDisabled()
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/auth/logout')
  ).toHaveLength(1)
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/device/deny')
  ).toHaveLength(0)
  await act(async () => {
    resolveLogout({ data: { success: true } })
    await logoutPromise
  })
  expect(await screen.findByText('Sign-in destination')).toBeVisible()
})

it('does not emit a duplicate toast when approve rejects with an already-handled error', async () => {
  const toastSpy = vi.spyOn(toast, 'error')
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return grantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/verify') return proofResponse()
    if (url === '/api/user/device/approve') {
      const error = new AxiosError(
        'Session expired!',
        'ERR_BAD_REQUEST',
        undefined,
        undefined,
        {
          status: 401,
          statusText: 'Unauthorized',
          headers: new AxiosHeaders(),
          config: { headers: new AxiosHeaders() },
          data: { success: false, message: 'Session expired!' },
        }
      )
      markServerErrorHandled(error)
      throw error
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  renderAuthorization()
  const user = userEvent.setup()
  await openVerification(user)
  await submitPassword(user)
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Authorize CLI' })).toBeEnabled()
  )
  expect(toastSpy).not.toHaveBeenCalled()
})

it('shows admin privilege error instead of invalid code when approve returns 403 AUTH_INSUFFICIENT_PRIVILEGE', async () => {
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return grantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/verify') return proofResponse()
    if (url === '/api/user/device/approve') {
      throw new AxiosError(
        'Request failed with status code 403',
        'ERR_BAD_REQUEST',
        undefined,
        undefined,
        {
          status: 403,
          statusText: 'Forbidden',
          headers: new AxiosHeaders(),
          config: { headers: new AxiosHeaders() },
          data: {
            success: false,
            code: 'AUTH_INSUFFICIENT_PRIVILEGE',
            message: 'admin privileges required',
          },
        }
      )
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  renderAuthorization()
  const user = userEvent.setup()
  await openVerification(user)
  await submitPassword(user)
  expect(
    await screen.findByText('Admin privileges are required for this action.')
  ).toBeVisible()
  expect(screen.queryByText('Invalid or expired code')).not.toBeInTheDocument()
})

it('auto-approves an armed app authorization once under StrictMode and hides dashboard CTA with 4500ms fallback', async () => {
  setWindowClosed(false)
  window.sessionStorage.setItem(
    PENDING_AUTO_APPROVE_KEY,
    JSON.stringify({ userCode: 'ABCDEFGH', createdAt: Date.now() })
  )
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url !== '/api/verify/methods') throw new Error(`Unexpected GET ${url}`)
    return {
      data: {
        success: true,
        data: {
          scope: 'cli.device.approve',
          methods: [{ method: 'session', available: true }],
          oauth_providers: [],
          password_encryption_enabled: false,
        },
      },
    }
  })
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return appGrantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'local-session-proof',
            scope: 'cli.device.approve',
            method: 'session',
            expires_at: 9999999999,
          },
        },
      }
    }
    if (url === '/api/user/device/approve') {
      return { data: { success: true, data: { approved: true } } }
    }
    throw new Error(`Unexpected POST ${url}`)
  })

  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  renderAuthorization('/cli/login?user_code=ABCD-EFGH', { strictMode: true })

  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(screen.getByText('Verification successful')).toBeVisible()
  expect(screen.getByText('Closing this page...')).toBeVisible()
  expect(screen.queryByText('Go to dashboard')).not.toBeInTheDocument()
  expect(screen.queryByText('CLI authorized')).not.toBeInTheDocument()
  expect(window.sessionStorage.getItem(PENDING_AUTO_APPROVE_KEY)).toBeNull()
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/device/approve')
  ).toHaveLength(1)

  await act(async () => {
    await vi.advanceTimersByTimeAsync(799)
  })
  expect(window.close).not.toHaveBeenCalled()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(1)
  })
  expect(window.close).toHaveBeenCalledTimes(1)

  await act(async () => {
    await vi.advanceTimersByTimeAsync(4499)
  })
  expect(screen.getByText('Closing this page...')).toBeVisible()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(1)
  })
  expect(
    screen.getByText(
      'You can close this page and return to 星镜拍 iOS/Android App.'
    )
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Go to dashboard' })
  ).not.toBeInTheDocument()
})

it('does not auto-approve signed-in visits without armed intent or with mismatched/expired intent', async () => {
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return appGrantResponse((body as { user_code: string }).user_code)
    }
    throw new Error(`Unexpected POST ${url}`)
  })

  const cases: Array<string | null> = [
    null,
    JSON.stringify({ userCode: 'ZZZZYYYY', createdAt: Date.now() }),
    JSON.stringify({ userCode: 'ABCDEFGH', createdAt: Date.now() - 6 * 60_000 }),
  ]

  for (const rawIntent of cases) {
    cleanup()
    window.sessionStorage.clear()
    if (rawIntent) {
      window.sessionStorage.setItem(PENDING_AUTO_APPROVE_KEY, rawIntent)
    }
    renderAuthorization('/cli/login?user_code=ABCD-EFGH')
    expect(
      await screen.findByRole('button', { name: 'Confirm authorization' })
    ).toBeEnabled()
    expect(
      vi
        .mocked(api.post)
        .mock.calls.filter(([url]) => url === '/api/user/device/approve')
    ).toHaveLength(0)
  }
})

it('clears armed intent and stops retrying when auto-approve returns 403', async () => {
  window.sessionStorage.setItem(
    PENDING_AUTO_APPROVE_KEY,
    JSON.stringify({ userCode: 'ABCDEFGH', createdAt: Date.now() })
  )
  vi.mocked(api.get).mockResolvedValue({
    data: {
      success: true,
      data: {
        scope: 'cli.device.approve',
        methods: [{ method: 'session', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      },
    },
  })
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return appGrantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'local-session-proof',
            scope: 'cli.device.approve',
            method: 'session',
            expires_at: 9999999999,
          },
        },
      }
    }
    if (url === '/api/user/device/approve') {
      throw new AxiosError(
        'Request failed with status code 403',
        'ERR_BAD_REQUEST',
        undefined,
        undefined,
        {
          status: 403,
          statusText: 'Forbidden',
          headers: new AxiosHeaders(),
          config: { headers: new AxiosHeaders() },
          data: {
            success: false,
            code: 'AUTH_INSUFFICIENT_PRIVILEGE',
            message: 'admin privileges required',
          },
        }
      )
    }
    throw new Error(`Unexpected POST ${url}`)
  })

  renderAuthorization('/cli/login?user_code=ABCD-EFGH')
  expect(
    await screen.findByText('Admin privileges are required for this action.')
  ).toBeVisible()
  expect(
    await screen.findByRole('button', { name: 'Confirm authorization' })
  ).toBeEnabled()
  expect(window.sessionStorage.getItem(PENDING_AUTO_APPROVE_KEY)).toBeNull()
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/device/approve')
  ).toHaveLength(1)
})

it('uses neutral copy when denying an app authorization request', async () => {
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return appGrantResponse((body as { user_code: string }).user_code)
    }
    if (url === '/api/user/device/deny') {
      return { data: { success: true } }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  renderAuthorization('/cli/login?user_code=ABCD-EFGH')
  await userEvent.click(await screen.findByRole('button', { name: 'Deny' }))
  expect(await screen.findByText('No credentials were issued.')).toBeVisible()
  expect(
    screen.queryByText('No credentials were issued to the CLI.')
  ).not.toBeInTheDocument()
})

it('clears stale auto-approve intent when looking up another failing device code', async () => {
  window.sessionStorage.setItem(
    PENDING_AUTO_APPROVE_KEY,
    JSON.stringify({ userCode: 'OLDDCODE', createdAt: Date.now() })
  )
  vi.mocked(api.post).mockResolvedValue({
    data: { success: false, message: 'invalid or expired user code' },
  })
  renderAuthorization('/cli/login?user_code=NEWC-ODE1')
  await waitFor(() => {
    expect(window.sessionStorage.getItem(PENDING_AUTO_APPROVE_KEY)).toBeNull()
  })
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/device/approve')
  ).toHaveLength(0)
})

it('fails closed to manual confirmation when sessionStorage throws', async () => {
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
    throw new Error('storage disabled')
  })
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw new Error('storage disabled')
  })
  vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
    throw new Error('storage disabled')
  })
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (url === '/api/user/device/code') {
      return appGrantResponse((body as { user_code: string }).user_code)
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  renderAuthorization('/cli/login?user_code=ABCD-EFGH')
  expect(
    await screen.findByRole('button', { name: 'Confirm authorization' })
  ).toBeEnabled()
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/device/approve')
  ).toHaveLength(0)
})
