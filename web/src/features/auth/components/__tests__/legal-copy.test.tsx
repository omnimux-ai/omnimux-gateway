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
import { act, cleanup, render, screen } from '@testing-library/react'
import i18next from 'i18next'
import { afterEach, expect, it, vi } from 'vitest'
import { z } from 'zod'

import { SignIn } from '../../sign-in'
import { LegalConsent } from '../legal-consent'
import { TermsFooter } from '../terms-footer'

const status = {
  user_agreement_enabled: true,
  privacy_policy_enabled: true,
  legal_consent_required: true,
  passkey_login: true,
}

vi.mock('@/hooks/use-status', () => ({ useStatus: () => ({ status }) }))
vi.mock('@/hooks/use-system-config', () => ({
  useSystemConfig: () => ({
    systemName: 'OmniMux',
    systemLogo: '',
    isLoading: false,
  }),
}))

afterEach(async () => {
  cleanup()
  vi.unstubAllGlobals()
  await i18next.changeLanguage('en')
})

it('updates both footer variants and policy links when the interface language changes', async () => {
  const signIn = 'By clicking sign in, you agree to our'
  const signUp = 'By creating an account, you agree to our'
  i18next.addResourceBundle('vi', 'translation', {
    [signIn]: 'Khi đăng nhập, bạn đồng ý với',
    [signUp]: 'Khi tạo tài khoản, bạn đồng ý với',
    'User Agreement': 'Thỏa thuận người dùng',
    'Privacy Policy': 'Chính sách quyền riêng tư',
    and: 'và',
  })
  const { rerender } = render(<TermsFooter status={status} />)
  expect(screen.getByText(signIn, { exact: false })).toBeInTheDocument()
  await act(async () => {
    await i18next.changeLanguage('vi')
  })
  expect(
    screen.getByText('Khi đăng nhập, bạn đồng ý với', { exact: false })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('link', { name: 'Thỏa thuận người dùng' })
  ).toHaveAttribute('href', '/terms')
  expect(
    screen.getByRole('link', { name: 'Chính sách quyền riêng tư' })
  ).toHaveAttribute('href', '/privacy')
  rerender(<TermsFooter status={status} variant='sign-up' />)
  expect(
    screen.getByText('Khi tạo tài khoản, bạn đồng ý với', { exact: false })
  ).toBeInTheDocument()
  rerender(
    <TermsFooter
      status={{
        ...status,
        user_agreement_enabled: false,
        privacy_policy_enabled: false,
      }}
    />
  )
  expect(screen.queryByRole('link')).not.toBeInTheDocument()
})

it('translates the consent connector while retaining its required unchecked state', async () => {
  i18next.addResourceBundle('vi', 'translation', {
    'I have read and agree to the': 'Tôi đã đọc và đồng ý với',
    'User Agreement': 'Thỏa thuận người dùng',
    'Privacy Policy': 'Chính sách quyền riêng tư',
    and: 'và',
  })
  await i18next.changeLanguage('vi')
  const onCheckedChange = vi.fn()
  render(
    <LegalConsent
      status={status}
      checked={false}
      onCheckedChange={onCheckedChange}
    />
  )
  expect(screen.getByRole('checkbox')).not.toBeChecked()
  expect(screen.getByText('và', { exact: false })).toBeInTheDocument()
  expect(
    screen.getByRole('link', { name: 'Thỏa thuận người dùng' })
  ).toHaveAttribute('href', '/terms')
  expect(
    screen.getByRole('link', { name: 'Chính sách quyền riêng tư' })
  ).toHaveAttribute('href', '/privacy')
  expect(
    screen.queryByText('and the', { exact: false })
  ).not.toBeInTheDocument()
  expect(onCheckedChange).not.toHaveBeenCalled()
})

it('shows CLI context on sign-in, avoids duplicate terms footer when consent checkbox is required, and hides unsupported Passkey', async () => {
  vi.stubGlobal('PublicKeyCredential', undefined)
  const root = createRootRoute({ component: () => <Outlet /> })
  const auth = createRoute({
    getParentRoute: () => root,
    id: '(auth)',
    component: () => <Outlet />,
  })
  const signIn = createRoute({
    getParentRoute: () => auth,
    path: 'sign-in',
    validateSearch: z.object({ redirect: z.string().optional() }),
    component: SignIn,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([signIn])]),
    history: createMemoryHistory({
      initialEntries: [
        '/sign-in?redirect=%2Fcli%2Flogin%3Fuser_code%3DABCD-EFGH',
      ],
    }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )

  expect(
    await screen.findByText('Sign in to continue CLI authorization')
  ).toBeVisible()
  expect(screen.getByRole('checkbox')).toBeInTheDocument()
  expect(
    screen.queryByText('By clicking sign in, you agree to our', {
      exact: false,
    })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Sign in with Passkey' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('Passkey is not supported on this device.')
  ).not.toBeInTheDocument()
})
