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
import i18next from 'i18next'
import { Toaster } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/http-client'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { OAuthConsent } from '..'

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

const sampleConsentView = {
  client_id: 'client_workbuddy',
  client_name: 'WorkBuddy Desktop',
  redirect_host: '127.0.0.1:43210',
  resource: 'https://omnimux.ai/mcp',
  requested_scopes: ['profile:read', 'model_relay:execute'],
  allowed_scopes: [
    'profile:read',
    'wallet:read',
    'research:read',
    'model_relay:execute',
  ],
  default_single_quota: 5_000_000,
  default_daily_quota: 25_000_000,
  quota_per_credit: 50_000,
  eligible_api_tokens: [
    {
      id: 77,
      name: 'WorkBuddy Key',
      group: 'default',
      remain_quota: 500_000,
      unlimited_quota: false,
    },
  ],
  expires_at: 9999999999,
}

function renderOAuthConsent(
  initialEntry = '/oauth/consent?flow=flow-123',
  onRedirect?: (url: string) => void
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const root = createRootRoute({ component: Outlet })
  const consent = createRoute({
    getParentRoute: () => root,
    path: '/oauth/consent',
    validateSearch: (search: Record<string, unknown>) => ({
      flow: typeof search.flow === 'string' ? search.flow : undefined,
    }),
    component: () => <OAuthConsent onRedirect={onRedirect} />,
  })
  const signIn = createRoute({
    getParentRoute: () => root,
    path: '/sign-in',
    validateSearch: (search: Record<string, unknown>) => ({
      redirect:
        typeof search.redirect === 'string' ? search.redirect : undefined,
    }),
    component: () => <div data-testid='sign-in-page' />,
  })
  const signUp = createRoute({
    getParentRoute: () => root,
    path: '/sign-up',
    validateSearch: (search: Record<string, unknown>) => ({
      redirect:
        typeof search.redirect === 'string' ? search.redirect : undefined,
    }),
    component: () => <div data-testid='sign-up-page' />,
  })
  const security = createRoute({
    getParentRoute: () => root,
    path: '/security',
    component: () => <div data-testid='security-page' />,
  })
  const router = createRouter({
    routeTree: root.addChildren([consent, signIn, signUp, security]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  render(
    <QueryClientProvider client={client}>
      <Toaster />
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

beforeEach(() => {
  void i18next.changeLanguage('en')
  useAuthStore.getState().auth.reset()
  useSystemConfigStore.getState().setLoading(false)
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('shows invalid request state when flow parameter is missing', async () => {
  renderOAuthConsent('/oauth/consent')
  expect(
    await screen.findByText('Invalid authorization request')
  ).toBeInTheDocument()
})

it('preserves the flow redirect target when signing in unauthenticated', async () => {
  const router = renderOAuthConsent('/oauth/consent?flow=flow-abc')
  await userEvent.click(
    await screen.findByRole('button', { name: 'Sign in to continue' })
  )
  await waitFor(() => {
    expect(router.state.location.pathname).toBe('/sign-in')
    expect(router.state.location.search).toEqual({
      redirect: '/oauth/consent?flow=flow-abc',
    })
  })
})

it('validates spend limits, approves selected scopes, and redirects safely', async () => {
  act(() => {
    useAuthStore.getState().auth.setBundle(structuredClone(bundle))
  })
  const getSpy = vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: { success: true, data: sampleConsentView },
  } as never)
  const postSpy = vi.spyOn(api, 'post').mockResolvedValueOnce({
    data: {
      success: true,
      data: { redirect_url: 'http://127.0.0.1:43210/cb?code=authcode&state=s' },
    },
  } as never)
  const redirected: string[] = []

  renderOAuthConsent('/oauth/consent?flow=flow-123', (url) =>
    redirected.push(url)
  )

  expect(await screen.findByText('Authorize WorkBuddy Desktop')).toBeVisible()
  expect(getSpy).toHaveBeenCalledWith(
    '/api/oauth2/consent/flow-123',
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )

  const singleInput = screen.getByLabelText('Single-request limit (credits)')
  const dailyInput = screen.getByLabelText('Daily limit (credits)')
  expect(singleInput).toHaveValue(100)
  expect(dailyInput).toHaveValue(500)

  // Single > daily blocks approve.
  await userEvent.clear(singleInput)
  await userEvent.type(singleInput, '600')
  expect(
    await screen.findByText('Single-request limit cannot exceed daily limit')
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Authorize client' })
  ).toBeDisabled()

  // Fix single limit, add research:read scope, approve.
  await userEvent.clear(singleInput)
  await userEvent.type(singleInput, '50')
  await userEvent.click(
    screen.getByRole('checkbox', { name: /Creator research/i })
  )

  const approveBtn = screen.getByRole('button', { name: 'Authorize client' })
  expect(approveBtn).toBeEnabled()
  await userEvent.click(approveBtn)

  await waitFor(() => {
    expect(postSpy).toHaveBeenCalledWith(
      '/api/oauth2/consent/flow-123',
      {
        decision: 'approve',
        scopes: ['profile:read', 'model_relay:execute', 'research:read'],
        max_single_quota: 2_500_000,
        max_daily_quota: 25_000_000,
        bound_api_token_id: 0,
      },
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    expect(redirected).toEqual([
      'http://127.0.0.1:43210/cb?code=authcode&state=s',
    ])
  })
})

it('rejects unsafe redirect schemes and supports deny decision', async () => {
  act(() => {
    useAuthStore.getState().auth.setBundle(structuredClone(bundle))
  })
  vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: { success: true, data: sampleConsentView },
  } as never)
  vi.spyOn(api, 'post')
    .mockResolvedValueOnce({
      data: { success: true, data: { redirect_url: 'javascript:alert(1)' } },
    } as never)
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: { redirect_url: 'http://127.0.0.1:43210/cb?error=access_denied' },
      },
    } as never)
  const redirected: string[] = []

  renderOAuthConsent('/oauth/consent?flow=flow-123', (url) =>
    redirected.push(url)
  )
  await screen.findByText('Authorize WorkBuddy Desktop')

  await userEvent.click(screen.getByRole('button', { name: 'Deny access' }))
  expect(
    await screen.findByText('Unsafe OAuth redirect target returned by server')
  ).toBeVisible()
  expect(redirected).toEqual([])

  await userEvent.click(screen.getByRole('button', { name: 'Deny access' }))
  await waitFor(() => {
    expect(redirected).toEqual([
      'http://127.0.0.1:43210/cb?error=access_denied',
    ])
  })
})

it('shows expired notice when the flow is invalid or already used', async () => {
  act(() => {
    useAuthStore.getState().auth.setBundle(structuredClone(bundle))
  })
  vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: {
      success: false,
      code: 'OAUTH_FLOW_INVALID',
      message: 'authorization request is invalid or expired',
    },
  } as never)

  renderOAuthConsent('/oauth/consent?flow=expired-flow')
  expect(await screen.findByText('Authorization request expired')).toBeVisible()
})
