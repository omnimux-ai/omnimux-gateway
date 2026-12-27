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

import { Sidebar, SidebarProvider } from '@/components/ui/sidebar'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { Channels } from '../../index'
import type { Channel } from '../../types'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
const clients: QueryClient[] = []
const originalAuth = useAuthStore.getState().auth

function channel(name: string, id = 3): Channel {
  return {
    id,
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

async function renderChannelsPage(
  searchGate: () => Promise<void>,
  items = [channel('prod')]
) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/ops') {
      return { data: { success: true, data: { retry_times: 0 } } }
    }
    if (url === '/api/channel/search') {
      await searchGate()
      return {
        data: {
          success: true,
          data: { items, total: items.length, type_counts: {} },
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
      <SidebarProvider>
        <Sidebar />
        <Channels />
      </SidebarProvider>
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

it('reads the current retry count and offers settings only to the root user', async () => {
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'root',
    role: ROLE.SUPER_ADMIN,
  })
  await renderChannelsPage(() => Promise.resolve())
  expect(
    await screen.findByRole('link', {
      name: /Max Retries: 0.*Retry Settings/,
    })
  ).toBeVisible()
})

it('opens and closes the mobile sidebar from the list without a shortcut', async () => {
  const user = userEvent.setup()
  vi.stubGlobal('innerWidth', 390)
  try {
    await renderChannelsPage(() => Promise.resolve())
    const trigger = screen.getByRole('button', { name: 'Toggle Sidebar' })
    await user.click(trigger)
    const sidebar = await screen.findByRole('dialog', { name: 'Sidebar' })
    await user.click(within(sidebar).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(trigger).toHaveFocus())
  } finally {
    vi.unstubAllGlobals()
  }
})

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

it.each(['card', 'table'])(
  'names each %s menu for its channel and masks the names when details are hidden',
  async (view) => {
    const user = userEvent.setup()
    localStorage.setItem('channels:view-mode', view)
    await renderChannelsPage(
      () => Promise.resolve(),
      [channel('prod'), channel('prod #3', 4), channel('prod', 5)]
    )
    const trigger = screen.getByRole('button', { name: 'Actions for prod #3' })
    expect(
      screen.getByRole('button', { name: 'Actions for prod #5' })
    ).toBeVisible()
    const numbered = screen.getByRole('button', {
      name: 'Actions for prod #3 #4',
    })

    trigger.focus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('menu')).toBeVisible()
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    expect(numbered).toHaveAttribute('aria-expanded', 'false')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(trigger).toHaveFocus())

    await user.click(screen.getByRole('button', { name: 'Hide' }))
    expect(screen.getAllByRole('button', { name: 'Open menu' })).toHaveLength(3)
    expect(
      screen.queryByRole('button', { name: /Actions for prod/ })
    ).not.toBeInTheDocument()
  }
)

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

it('opens all groups in table view by keyboard and returns focus on Escape', async () => {
  const user = userEvent.setup()
  await renderChannelsPage(() => Promise.resolve())
  await user.click(screen.getByRole('button', { name: 'Table view' }))
  const show = screen.getByRole('button', { name: 'All Groups (+1)' })
  expect(show).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByText('vip B')).not.toBeInTheDocument()

  show.focus()
  await user.keyboard('{Enter}')
  const popup = await screen.findByRole('dialog', { name: 'All Groups' })
  await waitFor(() => expect(popup).toHaveFocus())
  expect(
    within(popup).getByRole('heading', { name: 'All Groups' })
  ).toBeVisible()
  const list = within(popup).getByRole('list', { name: 'All Groups' })
  expect(
    within(list)
      .getAllByRole('listitem')
      .map((item) => item.textContent)
  ).toEqual(['vip', 'vip A', 'vip B'])
  expect(within(list).getByText('vip B')).toBeVisible()
  expect(show).toHaveAttribute('aria-expanded', 'true')

  await user.keyboard('{Escape}')
  await waitFor(() => {
    expect(show).toHaveAttribute('aria-expanded', 'false')
    expect(show).toHaveFocus()
  })
})

it('shows the remaining models in table view after the Models column is enabled', async () => {
  const user = userEvent.setup()
  await renderChannelsPage(
    () => Promise.resolve(),
    [{ ...channel('prod'), models: 'model-1,model-2,model-3' }]
  )
  await user.click(screen.getByRole('button', { name: 'Table view' }))
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(screen.getByRole('menuitemcheckbox', { name: 'Models' }))
  await user.keyboard('{Escape}')
  const show = await screen.findByRole('button', { name: 'All Models (+1)' })
  expect(screen.queryByText('model-3')).not.toBeInTheDocument()

  await user.click(show)
  const popup = await screen.findByRole('dialog', { name: 'All Models' })
  await waitFor(() => expect(popup).toHaveFocus())
  expect(
    within(popup).getByRole('heading', { name: 'All Models' })
  ).toBeVisible()
  const list = within(popup).getByRole('list', { name: 'All Models' })
  expect(
    within(list)
      .getAllByRole('listitem')
      .map((item) => item.textContent)
  ).toEqual(['model-1', 'model-2', 'model-3'])
  expect(within(list).getByText('model-3')).toBeVisible()
})

it('updates the remaining balance from the keyboard and masks its name when details are hidden', async () => {
  const user = userEvent.setup()
  const get = await renderChannelsPage(() => Promise.resolve())
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  get.mockImplementationOnce(async () => {
    await pending
    return { data: { success: true, balance: 120 } }
  })
  const action = screen.getByRole('button', { name: /Update Balance/ })
  action.focus()
  await user.keyboard('{Enter}')

  expect(
    get.mock.calls.some(([url]) => url === '/api/channel/update_balance/3')
  ).toBe(true)
  expect(action).toHaveAttribute('aria-busy', 'true')
  expect(action).toHaveFocus()
  release()
  await waitFor(() => expect(action).toHaveAttribute('aria-busy', 'false'))

  await user.click(screen.getByRole('button', { name: 'Hide' }))
  expect(
    screen.getByRole('button', { name: '••••, Update Balance' })
  ).toBeVisible()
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
    expect(await screen.findByText('Max Retries: 0')).toBeVisible()
    expect(screen.queryByRole('link', { name: /Retry Settings/ })).toBeNull()
    if (!sensitiveWrite) {
      const reason = 'No permission to perform this action'
      const create = screen.getByRole('button', { name: /Create Channel/ })
      expect(create).toBeDisabled()
      expect(create).toHaveAttribute('title', reason)
      expect(create).toHaveAccessibleDescription(reason)
      const user = userEvent.setup()
      screen.getByRole('button', { name: 'More actions' }).focus()
      await user.tab({ shift: true })
      expect(
        screen.getByRole('group', { name: `Create Channel, ${reason}` })
      ).toHaveFocus()
      expect(document.activeElement).not.toHaveAccessibleDescription(reason)
      expect(
        await screen.findByText(reason, {
          selector: '[data-slot=tooltip-content]',
        })
      ).toBeVisible()
    }
    expect(screen.getByRole('textbox', { name: placeholder })).toBe(
      screen.getByPlaceholderText(placeholder)
    )
    expect(
      screen.getByRole('textbox', { name: 'Filter by model...' })
    ).toBeVisible()
  }
)
