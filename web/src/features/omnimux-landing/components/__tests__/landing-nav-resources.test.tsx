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
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { CnNav } from '../../desktop/components/cn/nav'
import { LandingLangProvider } from '../../desktop/i18n'

// Forward the props Base UI puts on the rendered element (role, tabIndex) plus
// className and onClick so tests can distinguish router Link from raw <a>.
vi.mock('@tanstack/react-router', () => ({
  Link: (props: {
    to: string
    children: React.ReactNode
    role?: string
    tabIndex?: number
    className?: string
    onClick?: React.MouseEventHandler<HTMLAnchorElement>
  }) => (
    <a
      href={props.to}
      role={props.role}
      tabIndex={props.tabIndex}
      className={props.className}
      data-router-link='true'
      onClick={(event) => {
        event.preventDefault()
        props.onClick?.(event)
      }}
    >
      {props.children}
    </a>
  ),
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (select: (state: unknown) => unknown) =>
    select({ auth: { user: null } }),
}))
vi.mock('@/hooks/use-sidebar-config', () => ({
  useIsSidebarModuleVisible: () => false,
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function renderNav() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <div className='omc'>
        <LandingLangProvider lang='zh-CN'>
          <CnNav />
        </LandingLangProvider>
      </div>
    </QueryClientProvider>
  )
}

/**
 * The two resource destinations used to live only in the footer. The header
 * now carries a resources menu so both are reachable without scrolling.
 */
describe('landing nav resources menu', () => {
  it('sits directly after the pricing entry and opens the two destinations', async () => {
    renderNav()
    const navRow = screen.getByRole('navigation', { name: '主导航' })
    const entries = within(navRow)
      .getAllByRole('link')
      .map((node) => node.textContent ?? '')
    expect(entries).toContain('价格')

    const trigger = within(navRow).getByRole('button', { name: /资源/ })
    const triggerIndex = [...navRow.querySelectorAll('a, button')].indexOf(
      trigger
    )
    const pricingIndex = [...navRow.querySelectorAll('a, button')].indexOf(
      within(navRow).getByRole('link', { name: '价格' })
    )
    expect(triggerIndex).toBe(pricingIndex + 1)

    fireEvent.mouseDown(trigger, { button: 0 })
    fireEvent.click(trigger)

    const menu = await screen.findByRole('menu', {}, { timeout: 2000 })
    // Base UI renders menu items as `menuitem`, not `link`, even when the
    // item renders an anchor.
    const inspiration = within(menu).getByRole('menuitem', { name: '灵感社区' })
    const blog = within(menu).getByRole('menuitem', { name: '博客' })
    const docs = within(menu).getByRole('menuitem', { name: '开发文档' })
    expect(inspiration).toHaveAttribute('href', '/inspiration')
    expect(blog).toHaveAttribute('href', '/blog/zh')
    expect(blog).not.toHaveAttribute('target')
    expect(docs).toHaveAttribute(
      'href',
      'https://docs.omnimux.ai/zh/quickstart'
    )
    expect(docs).toHaveAttribute('target', '_blank')
    expect(docs).toHaveAttribute('rel', 'noopener noreferrer')
  })

  it('keeps both destinations out of the top-level row and the footer stays intact', () => {
    renderNav()
    const navRow = screen.getByRole('navigation', { name: '主导航' })
    expect(within(navRow).queryByRole('link', { name: '灵感社区' })).toBeNull()
    expect(within(navRow).queryByRole('link', { name: '博客' })).toBeNull()
    expect(within(navRow).queryByRole('link', { name: '开发文档' })).toBeNull()
  })

  it('routes pricing in the mobile sheet through Link and closes desktop menus when opening the sheet', async () => {
    renderNav()
    const navRow = screen.getByRole('navigation', { name: '主导航' })
    const toolsTrigger = within(navRow).getByRole('button', { name: /工具/ })
    fireEvent.mouseDown(toolsTrigger, { button: 0 })
    fireEvent.click(toolsTrigger)
    expect(await screen.findByRole('menu', {}, { timeout: 2000 })).toBeTruthy()

    const sheetTrigger = screen.getByRole('button', { name: /菜单|展开菜单/ })
    fireEvent.click(sheetTrigger)

    expect(screen.queryByRole('menu')).toBeNull()
    const sheet = document.querySelector('#cn-sheet') as HTMLElement
    expect(sheet).toBeTruthy()
    expect(sheet).toHaveClass('open')
    const pricingLink = within(sheet).getByRole('link', { name: '价格' })
    expect(pricingLink).toHaveAttribute('href', '/pricing')
    expect(pricingLink).toHaveAttribute('data-router-link', 'true')

    fireEvent.click(pricingLink)
    expect(sheet).not.toHaveClass('open')
  })

  it('closes an open desktop menu when viewport enters mobile breakpoint', async () => {
    let matches = false
    const listeners = new Set<EventListener>()
    vi.spyOn(window, 'matchMedia').mockImplementation(
      (query: string) =>
        ({
          get matches() {
            return query === '(max-width: 1020px)'
              ? matches
              : query.includes('prefers-reduced-motion')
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

    renderNav()
    const navRow = screen.getByRole('navigation', { name: '主导航' })
    const toolsTrigger = within(navRow).getByRole('button', { name: /工具/ })
    fireEvent.mouseDown(toolsTrigger, { button: 0 })
    fireEvent.click(toolsTrigger)
    expect(await screen.findByRole('menu', {}, { timeout: 2000 })).toBeTruthy()

    act(() => {
      matches = true
      for (const listener of listeners) {
        listener(new Event('change'))
      }
    })

    await waitFor(() => {
      expect(screen.queryByRole('menu')).toBeNull()
    })
  })
})
