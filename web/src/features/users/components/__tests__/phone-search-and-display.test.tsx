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
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import type { User } from '../../types'
import { UsersMutateDrawer } from '../users-mutate-drawer'
import { UsersProvider } from '../users-provider'
import { UsersTable } from '../users-table'

const clients: QueryClient[] = []

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
})

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  localStorage.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

async function renderUsersTable(items: User[]) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    return {
      data: {
        success: true,
        data: { items, total: items.length },
      },
    }
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const users = createRoute({
    getParentRoute: () => auth,
    path: 'users/',
    component: () => (
      <TooltipProvider>
        <UsersProvider>
          <UsersTable />
        </UsersProvider>
      </TooltipProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([users])]),
    history: createMemoryHistory({ initialEntries: ['/users/'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByText(items[0].username)
  return get
}

const sampleUsers: User[] = [
  {
    id: 102,
    username: 'sms_7a3b9c12',
    display_name: '小鹿',
    phone_masked: '+86138****8001',
    role: 1,
    status: 1,
    quota: 0,
    used_quota: 0,
    request_count: 0,
    group: 'default',
  },
  {
    id: 95,
    username: 'wx_91f0a8b3',
    display_name: '林夕',
    role: 1,
    status: 1,
    quota: 0,
    used_quota: 0,
    request_count: 0,
    group: 'default',
  },
]

it('shows updated phone placeholder, renders masked phone only when bound, and queries /api/user/search', async () => {
  const user = userEvent.setup()
  const get = await renderUsersTable(sampleUsers)

  const searchInput = screen.getByPlaceholderText(
    'Filter by username, name, email or phone...'
  )
  const phoneRow = screen.getByRole('row', { name: /sms_7a3b9c12/ })
  expect(within(phoneRow).getByText('+86138****8001')).toBeInTheDocument()

  const unboundRow = screen.getByRole('row', { name: /wx_91f0a8b3/ })
  expect(within(unboundRow).queryByText(/\*{4}/)).not.toBeInTheDocument()

  await user.type(searchInput, '13800138001')
  await waitFor(
    () =>
      expect(get).toHaveBeenCalledWith(
        '/api/user/search?keyword=13800138001&group=&p=1&page_size=20'
      ),
    { timeout: 2000 }
  )
})

it('renders masked phone on mobile cards only when bound', async () => {
  const originalMatchMedia = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...originalMatchMedia(query),
    matches: query.includes('max-width'),
  }))
  await renderUsersTable(sampleUsers)
  expect(screen.getByText('+86138****8001')).toBeInTheDocument()
  expect(screen.getAllByText(/\*{4}/)).toHaveLength(1)
})

it('loads and displays masked phone as a read-only binding field in UsersMutateDrawer', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    if (url === '/api/rbac/permissions') {
      return { data: { success: true, data: { resources: [] } } }
    }
    if (url === '/api/user/102') {
      return { data: { success: true, data: sampleUsers[0] } }
    }
    if (url === '/api/user/95') {
      return { data: { success: true, data: sampleUsers[1] } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)

  const { rerender } = render(
    <QueryClientProvider client={client}>
      <UsersProvider>
        <UsersMutateDrawer
          open
          onOpenChange={() => {}}
          currentRow={{ ...sampleUsers[0], phone_masked: undefined }}
        />
      </UsersProvider>
    </QueryClientProvider>
  )

  await waitFor(() =>
    expect(screen.getByDisplayValue('+86138****8001')).toBeDisabled()
  )

  rerender(
    <QueryClientProvider client={client}>
      <UsersProvider>
        <UsersMutateDrawer
          open
          onOpenChange={() => {}}
          currentRow={sampleUsers[1]}
        />
      </UsersProvider>
    </QueryClientProvider>
  )

  await waitFor(() => {
    const phoneInput = screen
      .getByText('Phone number')
      .parentElement?.querySelector('input')
    expect(phoneInput).toBeDisabled()
    expect(phoneInput).toHaveValue('-')
  })
})

it('ignores a slow getUser response from the previous row after switching users', async () => {
  let resolveSlowUser102!: (value: {
    data: { success: boolean; data: User }
  }) => void
  const slowUser102 = new Promise<{ data: { success: boolean; data: User } }>(
    (resolve) => {
      resolveSlowUser102 = resolve
    }
  )

  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    if (url === '/api/rbac/permissions') {
      return { data: { success: true, data: { resources: [] } } }
    }
    if (url === '/api/user/102') {
      return slowUser102
    }
    if (url === '/api/user/95') {
      return {
        data: {
          success: true,
          data: { ...sampleUsers[1], email: 'linxi@example.com' },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)

  const { rerender } = render(
    <QueryClientProvider client={client}>
      <UsersProvider>
        <UsersMutateDrawer
          open
          onOpenChange={() => {}}
          currentRow={{ ...sampleUsers[0], phone_masked: undefined }}
        />
      </UsersProvider>
    </QueryClientProvider>
  )

  rerender(
    <QueryClientProvider client={client}>
      <UsersProvider>
        <UsersMutateDrawer
          open
          onOpenChange={() => {}}
          currentRow={sampleUsers[1]}
        />
      </UsersProvider>
    </QueryClientProvider>
  )

  await waitFor(() => {
    expect(screen.getByDisplayValue('linxi@example.com')).toBeDisabled()
    const phoneInput = screen
      .getByText('Phone number')
      .parentElement?.querySelector('input')
    expect(phoneInput).toHaveValue('-')
  })

  // Resolve user 102 after user 95 has already loaded.
  resolveSlowUser102({
    data: {
      success: true,
      data: { ...sampleUsers[0], email: 'slow102@example.com' },
    },
  })
  await Promise.resolve()
  await new Promise((resolve) => setTimeout(resolve, 20))

  const phoneInput = screen
    .getByText('Phone number')
    .parentElement?.querySelector('input')
  expect(phoneInput).toHaveValue('-')
  expect(screen.queryByDisplayValue('+86138****8001')).not.toBeInTheDocument()
  expect(screen.getByDisplayValue('linxi@example.com')).toBeInTheDocument()
  expect(
    screen.queryByDisplayValue('slow102@example.com')
  ).not.toBeInTheDocument()
})
