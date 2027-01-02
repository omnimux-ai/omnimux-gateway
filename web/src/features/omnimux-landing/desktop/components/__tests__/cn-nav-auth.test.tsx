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
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

import { LANDING_COPIES, LandingLangProvider } from '../../i18n'
import { CnNav } from '../cn/nav'

const downloadLabel = LANDING_COPIES['zh-CN'].nav.download
const menuOpenLabel = LANDING_COPIES['zh-CN'].nav.menuOpen

function makeBundle(): AuthBundle {
  return {
    access_token: 'access-token',
    token_type: 'Bearer',
    access_expires_at: Math.floor(Date.now() / 1000) + 600,
    user: {
      id: 7,
      username: 'seller-li',
      display_name: '李掌柜',
      role: ROLE.USER,
      group: 'default',
    },
    session: {
      sid: 'session-a',
      current: true,
      login_method: 'password',
      ip: '127.0.0.1',
      user_agent: 'test',
      created_at: 100,
      last_active_at: 100,
      expires_at: 1000,
    },
  }
}

async function renderNav() {
  const root = createRootRoute()
  const index = createRoute({
    getParentRoute: () => root,
    path: '/',
    component: () => (
      <div className='omc'>
        <LandingLangProvider lang='zh-CN'>
          <CnNav />
        </LandingLangProvider>
      </div>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([index]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('button', { name: downloadLabel })
  return view
}

afterEach(() => {
  cleanup()
  document.body.style.overflow = ''
  useAuthStore.getState().auth.reset('idle')
})

describe('desktop CN nav auth state', () => {
  it('shows the login button when anonymous', async () => {
    useAuthStore.getState().auth.reset('complete')
    await renderNav()
    // 桌面导航与移动端 sheet 各一个登录入口
    expect(screen.getAllByRole('link', { name: '登录' })).toHaveLength(2)
    expect(screen.queryByRole('button', { name: '账户菜单' })).toBeNull()
  })

  it('shows an avatar that opens the account menu when authenticated', async () => {
    useAuthStore.getState().auth.setBundle(makeBundle())
    await renderNav()

    expect(screen.queryByRole('link', { name: '登录' })).toBeNull()
    const trigger = screen.getByRole('button', { name: '账户菜单' })
    await userEvent.click(trigger)

    expect(await screen.findByText('李掌柜')).toBeTruthy()
    const menu = document.querySelector('.cn-usermenu')
    expect(menu).toBeTruthy()
    const { getByText, queryByText } = within(menu as HTMLElement)
    expect(getByText('工作台')).toBeTruthy()
    expect(queryByText('控制台')).toBeNull()
    expect(getByText('个人资料')).toBeTruthy()
    expect(getByText('退出登录')).toBeTruthy()
    expect(getByText('用户')).toBeTruthy()
    expect(getByText('default')).toBeTruthy()
    expect(menu?.textContent).not.toContain('·')

    const sheet = document.querySelector('#cn-sheet') as HTMLElement
    expect(sheet).toBeTruthy()
    expect(
      within(sheet).getByRole('link', { name: '工作台' }).getAttribute('href')
    ).toBe('/influencer')
    expect(within(sheet).queryByRole('link', { name: '控制台' })).toBeNull()
  })

  it('shows localized super-admin role and group without middle dot', async () => {
    const base = makeBundle()
    useAuthStore.getState().auth.setBundle({
      ...base,
      user: {
        ...base.user,
        username: 'admin',
        display_name: 'Root User',
        role: ROLE.SUPER_ADMIN,
        group: 'default,pool',
      },
    })
    await renderNav()

    const trigger = screen.getByRole('button', { name: '账户菜单' })
    expect(trigger.textContent).toBe('A')
    await userEvent.click(trigger)

    const menu = document.querySelector('.cn-usermenu') as HTMLElement
    expect(menu).toBeTruthy()
    expect(within(menu).getByText('Root User')).toBeTruthy()
    expect(within(menu).getByText('超级管理员')).toBeTruthy()
    expect(within(menu).getByText('default,pool')).toBeTruthy()
    expect(within(menu).getByText('系统设置')).toBeTruthy()
    expect(menu.textContent).not.toContain('·')
  })

  it('places the download entry left of the avatar when authenticated', async () => {
    useAuthStore.getState().auth.setBundle(makeBundle())
    await renderNav()

    const download = screen.getByRole('button', { name: downloadLabel })
    const avatar = screen.getByRole('button', { name: '账户菜单' })
    const order = download.compareDocumentPosition(avatar)
    expect(order & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('locks body scroll when mobile sheet opens and restores it on Escape', async () => {
    useAuthStore.getState().auth.setBundle(makeBundle())
    await renderNav()

    const menuButton = screen.getByRole('button', { name: menuOpenLabel })
    await userEvent.click(menuButton)

    const sheet = document.querySelector('#cn-sheet')
    expect(sheet?.classList.contains('open')).toBe(true)
    expect(document.body.style.overflow).toBe('hidden')

    await userEvent.keyboard('{Escape}')
    expect(sheet?.classList.contains('open')).toBe(false)
    expect(document.body.style.overflow).toBe('')
  })

  it('restores prior non-empty body.style.overflow when unmounted with mobile sheet open', async () => {
    document.body.style.overflow = 'scroll'
    useAuthStore.getState().auth.setBundle(makeBundle())
    const { unmount } = await renderNav()

    expect(document.body.style.overflow).toBe('scroll')
    await userEvent.click(screen.getByRole('button', { name: menuOpenLabel }))

    const sheet = document.querySelector('#cn-sheet')
    expect(sheet?.classList.contains('open')).toBe(true)
    expect(document.body.style.overflow).toBe('hidden')

    unmount()
    expect(document.body.style.overflow).toBe('scroll')
  })

  it('closes the mobile sheet and unlocks body scroll when switching to desktop breakpoint', async () => {
    let matches = true
    const listeners = new Set<EventListener>()
    const matchMediaSpy = vi.spyOn(window, 'matchMedia').mockImplementation(
      (query: string) =>
        ({
          get matches() {
            return query === '(max-width: 1020px)' ? matches : false
          },
          media: query,
          onchange: null,
          addEventListener: (_type: string, listener: EventListener) => {
            if (query === '(max-width: 1020px)') {
              listeners.add(listener)
            }
          },
          removeEventListener: (_type: string, listener: EventListener) => {
            if (query === '(max-width: 1020px)') {
              listeners.delete(listener)
            }
          },
          addListener: () => {},
          removeListener: () => {},
          dispatchEvent: () => false,
        }) as unknown as MediaQueryList
    )

    try {
      useAuthStore.getState().auth.setBundle(makeBundle())
      await renderNav()

      await userEvent.click(screen.getByRole('button', { name: menuOpenLabel }))
      const sheet = document.querySelector('#cn-sheet')
      expect(sheet?.classList.contains('open')).toBe(true)
      expect(document.body.style.overflow).toBe('hidden')

      act(() => {
        matches = false
        for (const listener of listeners) {
          listener(new Event('change'))
        }
      })

      expect(sheet?.classList.contains('open')).toBe(false)
      expect(document.body.style.overflow).toBe('')
    } finally {
      matchMediaSpy.mockRestore()
    }
  })

  it('clamps mobile sheet height and enables internal scrolling in desktop-cn.css', () => {
    const css = readFileSync(
      resolve('src/features/omnimux-landing/desktop/desktop-cn.css'),
      'utf8'
    )
    const mediaStart = css.indexOf('@media (max-width:1020px)')
    const mediaEnd = css.indexOf('@media (max-width:560px)', mediaStart)
    const sheetBlock = css.slice(mediaStart, mediaEnd)
    expect(mediaStart).toBeGreaterThan(-1)
    expect(mediaEnd).toBeGreaterThan(mediaStart)
    expect(sheetBlock).toContain(
      'max-height:calc(100dvh - 90px - env(safe-area-inset-bottom,0px))'
    )
    expect(sheetBlock).toContain('overflow-y:auto')
    expect(sheetBlock).toContain('overscroll-behavior:contain')
    expect(sheetBlock).toContain(
      '.omc .sheet > *,\n.omc .sheet-group > * {flex-shrink:0}'
    )
  })

  it('compacts narrow-desktop header spacing and hides brand badge before the mobile breakpoint', () => {
    const css = readFileSync(
      resolve('src/features/omnimux-landing/desktop/desktop-cn.css'),
      'utf8'
    )
    const mobileStart = css.indexOf('@media (max-width:1020px)')
    const narrowStart = css.indexOf(
      '@media (min-width:1021px) and (max-width:1160px)'
    )
    const tightStart = css.indexOf(
      '@media (min-width:1021px) and (max-width:1080px)'
    )
    expect(mobileStart).toBeGreaterThan(-1)
    expect(narrowStart).toBeGreaterThan(-1)
    expect(tightStart).toBeGreaterThan(narrowStart)
    expect(tightStart).toBeLessThan(mobileStart)

    const beforeMobile = css.slice(0, mobileStart)
    expect(beforeMobile).toContain(
      '.omc .nav-links a,\n.omc .nav-links button {white-space:nowrap}'
    )
    expect(beforeMobile).toContain('.omc .nav-end {flex:none}')

    const narrowBlock = css.slice(narrowStart, tightStart)
    expect(narrowBlock).toContain(
      '.omc .nav-links a,\n.omc .nav-links button {padding:0 8px;font-size:14px}'
    )
    expect(narrowBlock).toContain(
      '.omc .nav-end .btn-sm {padding:0 12px;gap:4px;font-size:14px}'
    )

    const tightBlock = css.slice(tightStart, mobileStart)
    expect(tightBlock).toContain('.omc .brand small {display:none}')
  })
})
