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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { Toaster } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import type { OAuthGrantItem } from '../../api'
import { ConnectedOAuthAppsCard } from '../connected-oauth-apps-card'

const sampleGrant: OAuthGrantItem = {
  grant_id: 'omg_123',
  client_id: 'client_workbuddy',
  client_name: 'WorkBuddy Desktop',
  resource: 'https://omnimux.ai/mcp',
  scopes: ['profile:read', 'model_relay:execute'],
  bound_api_token_id: 11,
  bound_api_token_name: 'WorkBuddy Token',
  bound_api_token_group: 'default',
  max_single_quota: 5_000_000,
  max_daily_quota: 25_000_000,
  daily_spent_quota: 600_000,
  daily_spent_day_utc: '2026-12-15',
  last_used_at: 1797320000,
  created_at: 1797300000,
}

function renderCard() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <Toaster />
      <ConnectedOAuthAppsCard />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  void i18next.changeLanguage('en')
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: 1,
  })
})

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('shows empty state when no OAuth grants exist', async () => {
  vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: {
      success: true,
      data: { items: [], quota_per_credit: 50_000 },
    },
  } as never)

  renderCard()
  expect(
    await screen.findByText('No connected MCP clients')
  ).toBeInTheDocument()
})

it('validates spend caps, updates limits via PATCH, and filters eligible API keys', async () => {
  let grants = [sampleGrant]
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/user/oauth_grants') {
      return {
        data: {
          success: true,
          data: { items: grants, quota_per_credit: 50_000 },
        },
      } as never
    }
    if (String(url).startsWith('/api/token/')) {
      return {
        data: {
          success: true,
          data: {
            items: [
              {
                id: 11,
                name: 'WorkBuddy Token',
                key: '',
                status: 1,
                remain_quota: 1_000_000,
                used_quota: 0,
                unlimited_quota: false,
                expired_time: -1,
                created_time: 1,
                accessed_time: 1,
                group: 'default',
                model_limits_enabled: false,
                model_limits: '',
                allow_ips: '',
              },
              {
                id: 12,
                name: 'IP Restricted Key',
                key: '',
                status: 1,
                remain_quota: 500_000,
                used_quota: 0,
                unlimited_quota: false,
                expired_time: -1,
                created_time: 1,
                accessed_time: 1,
                group: 'default',
                model_limits_enabled: false,
                model_limits: '',
                allow_ips: '1.2.3.4',
              },
              {
                id: 13,
                name: 'Expired Eligible Key',
                key: '',
                status: 1,
                remain_quota: 500_000,
                used_quota: 0,
                unlimited_quota: false,
                expired_time: 1000,
                created_time: 1,
                accessed_time: 1,
                group: 'default',
                model_limits_enabled: false,
                model_limits: '',
                allow_ips: '',
              },
            ],
            total: 3,
            page: 1,
            page_size: 100,
          },
        },
      } as never
    }
    throw new Error(`Unexpected GET ${String(url)}`)
  })
  const patchSpy = vi
    .spyOn(api, 'patch')
    .mockImplementation(async (_url, payload) => {
      const update = payload as {
        max_single_quota: number
        max_daily_quota: number
        bound_api_token_id: number
      }
      grants = [
        {
          ...sampleGrant,
          max_single_quota: update.max_single_quota,
          max_daily_quota: update.max_daily_quota,
          bound_api_token_id: update.bound_api_token_id,
        },
      ]
      return { data: { success: true, data: grants[0] } } as never
    })

  renderCard()
  expect(await screen.findByText('WorkBuddy Desktop')).toBeVisible()
  expect(screen.getByText('12 / 500 credits today')).toBeVisible()
  expect(screen.getByText('Max 100 per request')).toBeVisible()
  expect(screen.getByText('Model relay')).toBeVisible()

  await userEvent.click(screen.getByRole('button', { name: 'Edit limits' }))
  const singleInput = await screen.findByLabelText(
    'Single-request limit (credits)'
  )
  expect(singleInput).toHaveValue(100)

  // Verify expired and IP-restricted API tokens are excluded from the dropdown.
  const combobox = screen.getByRole('combobox', { name: 'Billing API key' })
  await waitFor(() => expect(combobox).toBeEnabled())
  await userEvent.click(combobox)
  expect(
    await screen.findByRole('option', {
      name: 'WorkBuddy Token (default, 20 credits)',
    })
  ).toBeInTheDocument()
  expect(screen.queryByRole('option', { name: /IP Restricted Key/ })).toBeNull()
  expect(
    screen.queryByRole('option', { name: /Expired Eligible Key/ })
  ).toBeNull()
  await userEvent.keyboard('{Escape}')

  // Invalid single > daily
  await userEvent.clear(singleInput)
  await userEvent.type(singleInput, '900')
  expect(
    await screen.findByText('Single-request limit cannot exceed daily limit')
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()

  await userEvent.clear(singleInput)
  await userEvent.type(singleInput, '200')
  await userEvent.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() => {
    expect(patchSpy).toHaveBeenCalledWith(
      '/api/user/oauth_grants/omg_123',
      {
        max_single_quota: 10_000_000,
        max_daily_quota: 25_000_000,
        bound_api_token_id: 11,
      },
      expect.any(Object)
    )
  })
})

it('revokes an authorized client after confirmation', async () => {
  let grants = [sampleGrant]
  vi.spyOn(api, 'get').mockImplementation(
    async () =>
      ({
        data: {
          success: true,
          data: { items: grants, quota_per_credit: 50_000 },
        },
      }) as never
  )
  const deleteSpy = vi.spyOn(api, 'delete').mockImplementation(async () => {
    grants = []
    return { data: { success: true, data: { revoked: true } } } as never
  })

  renderCard()
  expect(await screen.findByText('WorkBuddy Desktop')).toBeVisible()

  await userEvent.click(screen.getByRole('button', { name: 'Revoke' }))
  expect(await screen.findByText('Revoke client access')).toBeVisible()

  const revokeButtons = screen.getAllByRole('button', { name: 'Revoke' })
  const confirmButton = revokeButtons.at(-1)
  expect(confirmButton).toBeDefined()
  if (confirmButton) {
    await userEvent.click(confirmButton)
  }

  await waitFor(() => {
    expect(deleteSpy).toHaveBeenCalledWith(
      '/api/user/oauth_grants/omg_123',
      expect.any(Object)
    )
    expect(screen.getByText('No connected MCP clients')).toBeVisible()
  })
})
