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
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { Channel } from '../../types'
import { ChannelsPrimaryButtons } from '../channels-primary-buttons'
import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
const clients: QueryClient[] = []
const originalAuth = useAuthStore.getState().auth

function channel(name: string): Channel {
  return {
    id: 3,
    type: 1,
    key: '',
    status: 1,
    name,
    created_time: 0,
    test_time: 0,
    response_time: 0,
    other: '',
    balance: 0,
    balance_updated_time: 0,
    models: 'gpt-4o',
    group: 'vip,vip A,vip B',
    used_quota: 0,
    other_info: '',
    remark: '',
    max_input_tokens: 0,
    channel_info: {
      is_multi_key: false,
      multi_key_size: 0,
      multi_key_polling_index: 0,
      multi_key_mode: 'random',
    },
    settings: '{}',
  }
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  localStorage.clear()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
})

async function renderChannelsPage(searchGate: () => Promise<void>) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/search') {
      await searchGate()
      return {
        data: {
          success: true,
          data: { items: [channel('prod')], total: 1, type_counts: {} },
        },
      }
    }
    return { data: { success: true, data: ['vip', 'vip A', 'vip B'] } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const channelsRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    component: () => (
      <ChannelsProvider>
        <ChannelsPrimaryButtons />
        <ChannelsTable />
      </ChannelsProvider>
    ),
  })
  const initialEntry =
    '/channels/?filter=prod&group=%5B%22vip%22%5D&status=%5B%22enabled%22%5D&model=gpt-4o'
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  expect((await screen.findAllByText('prod')).length).toBeGreaterThan(0)
  return get
}

it('refetches the channel list with the current filters and marks Refresh busy while it runs', async () => {
  let gate = Promise.resolve()
  const get = await renderChannelsPage(() => gate)
  const searchCalls = () =>
    get.mock.calls.filter(([url]) => url === '/api/channel/search')
  const refresh = screen.getByRole('button', { name: 'Refresh' })
  expect(searchCalls()).toHaveLength(1)
  expect(refresh).toHaveAttribute('aria-busy', 'false')

  let release!: () => void
  gate = new Promise((resolve) => {
    release = resolve
  })
  await userEvent.click(refresh)

  await waitFor(() => expect(searchCalls()).toHaveLength(2))
  expect(searchCalls()[1][1]?.params).toEqual(searchCalls()[0][1]?.params)
  expect(refresh).toHaveAttribute('aria-busy', 'true')
  release()
  await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'false'))
})

it('opens the named channel menu by keyboard and returns focus on Escape', async () => {
  const user = userEvent.setup()
  await renderChannelsPage(() => Promise.resolve())
  const trigger = screen.getByRole('button', { name: 'More actions' })
  trigger.focus()
  await user.keyboard('{Enter}')
  expect(await screen.findByRole('menu')).toBeVisible()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(trigger).toHaveFocus())
})

it('shares the Sort by ID setting between the keyboard switch and the More actions menu', async () => {
  const user = userEvent.setup()
  await renderChannelsPage(() => Promise.resolve())
  const sortSwitch = screen.getByRole('switch', { name: 'Sort by ID' })
  expect(sortSwitch).toHaveAttribute('type', 'button')
  expect(sortSwitch).toHaveAttribute('aria-checked', 'false')

  sortSwitch.focus()
  await user.keyboard('{Enter}')
  expect(sortSwitch).toHaveAttribute('aria-checked', 'true')

  await user.click(screen.getByRole('button', { name: 'More actions' }))
  const menuItem = await screen.findByRole('menuitemcheckbox', {
    name: 'Sort by ID',
    checked: true,
  })
  await user.click(menuItem)
  expect(sortSwitch).toHaveAttribute('aria-checked', 'false')

  await user.keyboard('{Escape}')
  sortSwitch.focus()
  await user.keyboard(' ')
  expect(sortSwitch).toHaveAttribute('aria-checked', 'true')
})

it('exposes each channel heading and its named list of distinct groups', async () => {
  await renderChannelsPage(() => Promise.resolve())
  const list = screen.getByRole('list', { name: 'Channels' })
  const [card] = within(list).getAllByRole('listitem')
  expect(
    within(card).getByRole('heading', { level: 3, name: 'prod' })
  ).toBeVisible()
  const article = within(card).getByRole('article')
  const groups = within(article).getByRole('list', { name: 'Groups' })
  expect(
    within(groups)
      .getAllByRole('listitem')
      .map((item) => item.textContent)
  ).toEqual(['vip', 'vip A', 'vip B'])
})

it.each([
  [false, false, 'Filter by name or ID...'],
  [true, false, 'Filter by name or ID...'],
  [false, true, 'Filter by name or ID...'],
  [true, true, 'Filter by name, ID, or key...'],
] as const)(
  'uses the supported search fields with sensitive_write=%s and secret_view=%s',
  async (sensitiveWrite, secretView, placeholder) => {
    useAuthStore.getState().auth.setUser({
      id: 10,
      username: 'operator',
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          channel: {
            read: true,
            sensitive_write: sensitiveWrite,
            secret_view: secretView,
          },
        },
      },
    })
    await renderChannelsPage(() => Promise.resolve())
    expect(screen.getByRole('textbox', { name: placeholder })).toBe(
      screen.getByPlaceholderText(placeholder)
    )
    expect(
      screen.getByRole('textbox', { name: 'Filter by model...' })
    ).toBeVisible()
  }
)
