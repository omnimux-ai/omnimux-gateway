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
import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { CnNav } from '../../desktop/components/cn/nav'
import { LANDING_COPIES, LandingLangProvider } from '../../desktop/i18n'
import type { LandingLang } from '../../desktop/i18n/types'
import {
  STANDALONE_TOOL_PATHS,
  TOOL_PATHS,
  TOOLS_HUB_PATHS,
} from '../../desktop/tools/content'

vi.mock('@tanstack/react-router', () => ({
  Link: (props: { to: string; children: React.ReactNode }) => (
    <a href={props.to}>{props.children}</a>
  ),
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (select: (state: unknown) => unknown) =>
    select({ auth: { user: null } }),
}))
vi.mock('@/hooks/use-sidebar-config', () => ({
  useIsSidebarModuleVisible: () => false,
}))

function renderNav(lang: LandingLang = 'zh-CN') {
  // CnNav reads the sidebar visibility toggle through useStatus (React Query).
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <div className='omc'>
        <LandingLangProvider lang={lang}>
          <CnNav />
        </LandingLangProvider>
      </div>
    </QueryClientProvider>
  )
}

describe('landing nav tools menu', () => {
  it('groups the creative tool pages and the Agent entry pages by name only', async () => {
    renderNav()
    const trigger = screen.getByRole('button', { name: /工具/ })
    fireEvent.mouseDown(trigger, { button: 0 })
    fireEvent.click(trigger)

    const menu = await screen.findByRole('menu', {}, { timeout: 2000 })
    const agentGroup = within(menu).getByText('Agent')
    const mobileGroup = within(menu).getByText('移动端')
    const creativeGroup = within(menu).getByText('创意')
    expect(
      agentGroup.compareDocumentPosition(mobileGroup) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(
      mobileGroup.compareDocumentPosition(creativeGroup) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    const mobileApp = within(menu).getByRole('menuitem', { name: '创造她 App' })
    expect(mobileApp).toHaveAttribute(
      'href',
      'https://museher.omnimux.ai/?lang=zh'
    )
    expect(mobileApp).toHaveAttribute('target', '_blank')
    expect(mobileApp).toHaveAttribute('rel', 'noopener noreferrer')
    const video = within(menu).getByRole('link', { name: 'TikTok 视频下载' })
    const photo = within(menu).getByRole('link', { name: 'TikTok 图文下载' })
    const transcript = within(menu).getByRole('link', {
      name: 'TikTok 字幕提取',
    })
    const avatar = within(menu).getByRole('link', {
      name: 'TikTok 头像下载',
    })
    expect(video).toHaveAttribute('href', '/zh/tools/tiktok-video-downloader')
    expect(photo).toHaveAttribute('href', '/zh/tools/tiktok-photo-downloader')
    expect(transcript).toHaveAttribute(
      'href',
      '/zh/tools/tiktok-transcript-generator'
    )
    expect(avatar).toHaveAttribute(
      'href',
      '/zh/tools/tiktok-profile-picture-downloader'
    )
    expect(
      within(menu).getByRole('link', { name: 'TikTok 安全区检测' })
    ).toHaveAttribute('href', '/zh/tools/tiktok-safe-zone-checker')
    // The compliance tagger, tools hub, and Agent entry pages hang off the same menu.
    expect(
      within(menu).getByRole('link', { name: 'AI 图片生成' })
    ).toHaveAttribute('href', '/zh/tools/ai-image-generator')
    expect(
      within(menu).getByRole('link', { name: 'AI 虚拟试穿' })
    ).toHaveAttribute('href', '/zh/tools/virtual-try-on')
    expect(within(menu).getByRole('link', { name: 'AI 网红' })).toHaveAttribute(
      'href',
      '/influencer'
    )
    expect(
      within(menu).getByRole('link', { name: 'Amazon AI 合规标记' })
    ).toHaveAttribute('href', '/zh/tools/synthetic-performer-tagger')
    const creativeHrefs = within(menu)
      .getAllByRole('link')
      .map((link) => link.getAttribute('href'))
    expect(creativeHrefs.indexOf('/zh/tools/virtual-try-on')).toBeLessThan(
      creativeHrefs.indexOf('/influencer')
    )
    expect(creativeHrefs.indexOf('/influencer')).toBeLessThan(
      creativeHrefs.indexOf('/zh/tools/synthetic-performer-tagger')
    )
    const sheet = document.querySelector('#cn-sheet')
    expect(sheet).toBeTruthy()
    expect(
      within(sheet as HTMLElement).getByRole('link', { name: 'AI 网红' })
    ).toHaveAttribute('href', '/influencer')
    const sheetMobileApp = within(sheet as HTMLElement).getByRole('link', {
      name: '创造她 App',
    })
    expect(sheetMobileApp).toHaveAttribute(
      'href',
      'https://museher.omnimux.ai/?lang=zh'
    )
    expect(sheetMobileApp).toHaveAttribute('target', '_blank')
    expect(sheetMobileApp).toHaveAttribute('rel', 'noopener noreferrer')
    expect(
      within(menu).getByRole('link', { name: '全部工具' })
    ).toHaveAttribute('href', '/zh/tools')
    expect(within(menu).getByRole('link', { name: 'CLI' })).toHaveAttribute(
      'href',
      '/zh/cli'
    )
    expect(within(menu).getByRole('link', { name: 'Skills' })).toHaveAttribute(
      'href',
      '/zh/skills'
    )
    // Names only: no descriptions.
    expect(within(menu).queryByText(/MP4|原图/)).toBeNull()
  })

  it('no longer offers a For AI navigation entry', () => {
    renderNav()
    expect(screen.queryByRole('link', { name: 'For AI' })).toBeNull()
  })

  it.each(['en', 'zh-CN', 'zh-TW', 'ja', 'es', 'id'] as const)(
    'routes top tool menu links to localized paths for %s',
    async (lang) => {
      const view = renderNav(lang)
      const trigger = screen.getByRole('button', {
        name: new RegExp(LANDING_COPIES[lang].nav.tools),
      })
      fireEvent.mouseDown(trigger, { button: 0 })
      fireEvent.click(trigger)

      const menu = await screen.findByRole('menu', {}, { timeout: 2000 })
      const hrefs = within(menu)
        .getAllByRole('link')
        .map((link) => link.getAttribute('href'))
      expect(hrefs).toContain(TOOL_PATHS[lang].video)
      expect(hrefs).toContain(TOOL_PATHS[lang].photo)
      expect(hrefs).toContain(TOOL_PATHS[lang].transcript)
      expect(hrefs).toContain(TOOL_PATHS[lang].avatar)
      expect(hrefs).toContain(STANDALONE_TOOL_PATHS[lang].safeZone)
      expect(hrefs).toContain(STANDALONE_TOOL_PATHS[lang].aiImageGenerator)
      expect(hrefs).toContain(STANDALONE_TOOL_PATHS[lang].virtualTryOn)
      expect(hrefs).toContain('/influencer')
      expect(
        within(menu).getByRole('link', {
          name: LANDING_COPIES[lang].nav.toolsMenu.aiInfluencer,
        })
      ).toHaveAttribute('href', '/influencer')
      expect(hrefs).toContain(STANDALONE_TOOL_PATHS[lang].complianceTagger)
      expect(hrefs).toContain(TOOLS_HUB_PATHS[lang])
      const localizedMobileApp = within(menu).getByRole('menuitem', {
        name: LANDING_COPIES[lang].nav.toolsMenu.mobileApp,
      })
      const expectedMobileHref = lang.startsWith('zh')
        ? 'https://museher.omnimux.ai/?lang=zh'
        : 'https://museher.omnimux.ai'
      expect(localizedMobileApp).toHaveAttribute('href', expectedMobileHref)
      expect(localizedMobileApp).toHaveAttribute('target', '_blank')
      expect(localizedMobileApp).toHaveAttribute('rel', 'noopener noreferrer')
      view.unmount()
    }
  )
})
