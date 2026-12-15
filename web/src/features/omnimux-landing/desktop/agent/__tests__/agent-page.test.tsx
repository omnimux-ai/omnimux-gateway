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

import {
  AGENT_LOCALES,
  AGENT_MCP_TOOLS,
  AGENT_MCP_TOOLSET_IDS,
  AGENT_PATHS,
  AGENT_SKILLS,
  AGENT_STDIO_TOOLS,
  AGENT_STDIO_TOOLSET_IDS,
  EXAMPLE_TIKTOK_URL,
  type AgentKind,
  type AgentLocale,
} from '../content'
import { AgentPage } from '../index'
import { AGENT_PAGES } from '../locales'

vi.mock('@tanstack/react-router', () => ({
  Link: (props: { to: string; children: React.ReactNode }) => (
    <a href={props.to}>{props.children}</a>
  ),
  useNavigate: () => vi.fn(),
  useRouter: () => ({ subscribe: () => () => {} }),
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (select: (state: unknown) => unknown) =>
    select({ auth: { user: null } }),
}))
vi.mock('@/hooks/use-sidebar-config', () => ({
  useIsSidebarModuleVisible: () => false,
}))
vi.mock('@/hooks/use-copy-to-clipboard', () => ({
  useCopyToClipboard: () => ({
    copiedText: null,
    copyToClipboard: () => Promise.resolve(true),
  }),
}))

function renderPage(kind: AgentKind, locale: AgentLocale = 'zh-CN') {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <AgentPage kind={kind} locale={locale} />
    </QueryClientProvider>
  )
}

describe('Agent entry pages', () => {
  it('updates install target path, agents.md prompt, and setup command when switching Agent host', () => {
    const view = renderPage('skills')
    const installCard = view.container.querySelector(
      '.agent-install'
    ) as HTMLElement
    expect(installCard).not.toBeNull()

    expect(
      within(installCard).getByText('~/.claude/skills/ (--target claude)')
    ).toBeInTheDocument()
    expect(
      within(installCard).getByText(
        'npm install -g @omnimux/cli && omnimux skill install --user --target claude'
      )
    ).toBeInTheDocument()

    const hostTabs = within(installCard).getByRole('tablist', {
      name: '选择目标 Agent 宿主',
    })
    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'Codex' }))

    expect(
      within(installCard).getByText('~/.codex/skills/ (--target codex)')
    ).toBeInTheDocument()
    expect(
      within(installCard).getByText(
        'npm install -g @omnimux/cli && omnimux skill install --user --target codex'
      )
    ).toBeInTheDocument()
    expect(
      within(installCard).getByText(
        /按当前宿主 Codex 选择推荐接入方式.*--target codex/
      )
    ).toBeInTheDocument()
    expect(screen.queryByText('omnimux doctor 检查项目')).toBeNull()
    const bridge = view.container.querySelector(
      '.agent-track-bridge'
    ) as HTMLElement
    expect(bridge).not.toBeNull()
    expect(
      within(bridge).getByRole('link', { name: /MCP 直连协议/ })
    ).toHaveAttribute('href', '/zh/mcp')
    expect(
      within(bridge).getByRole('link', { name: /命令行与环境变量/ })
    ).toHaveAttribute('href', '/zh/cli')

    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'Cursor' }))
    expect(
      within(installCard).getByText(
        'npm install -g @omnimux/cli && omnimux skill install --dir ~/.cursor/skills'
      )
    ).toBeInTheDocument()

    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'WorkBuddy' }))
    expect(
      within(installCard).getByText(
        '~/.workbuddy-ai/skills/ (--target workbuddy)'
      )
    ).toBeInTheDocument()

    // Every host tab renders an inline SVG icon (no placeholder dot) and the
    // compatibility chips render brand SVGs rather than single-letter initials.
    const tabs = within(hostTabs).getAllByRole('tab')
    expect(tabs).toHaveLength(6)
    for (const tab of tabs) {
      expect(tab.querySelector('svg')).not.toBeNull()
    }
    const chips = view.container.querySelectorAll('.agent-flow .agent-chip')
    expect(chips).toHaveLength(5)
    for (const chip of chips) {
      const slot = chip.querySelector('i')
      expect(slot?.querySelector('svg')).not.toBeNull()
      expect(slot?.textContent?.trim() ?? '').not.toMatch(/^[A-Z]$/)
    }
  })

  it('wraps inline CLI flags in non-wrapping code.agent-flag elements without altering capability copy', () => {
    const zhView = renderPage('skills', 'zh-CN')
    const zhFlow = zhView.container.querySelector('.agent-flow') as HTMLElement
    const zhFlags = [
      ...zhFlow.querySelectorAll('.agent-cap code.agent-flag'),
    ].map((node) => node.textContent)
    expect(zhFlags).toEqual(['--target', '--dir', '--only'])
    const zhBodies = [
      ...zhFlow.querySelectorAll('.agent-cap > span > span'),
    ].map((node) => node.textContent)
    expect(zhBodies).toContain('支持 --target claude/codex/workbuddy 与 --dir')
    zhView.unmount()

    const enView = renderPage('skills', 'en')
    const enFlags = [
      ...enView.container.querySelectorAll(
        '.agent-flow .agent-cap code.agent-flag'
      ),
    ].map((node) => node.textContent)
    expect(enFlags).toEqual(['--target', '--dir', '--only'])
    enView.unmount()
  })

  it('swaps install step to split-flow login and doctor/setup with accessible ARIA states', () => {
    const view = renderPage('cli')
    const stepBody = view.container.querySelector(
      '.agent-stepbody'
    ) as HTMLElement
    expect(stepBody).not.toBeNull()
    const rail = screen.getByRole('tablist', { name: '配置步骤' })
    const first = within(rail).getByRole('tab', { name: /安装 CLI/ })
    const second = within(rail).getByRole('tab', { name: /分流登录授权/ })
    const third = within(rail).getByRole('tab', { name: /环境体检与可选 MCP/ })

    expect(
      within(stepBody).getByText('npm install -g @omnimux/cli')
    ).toBeInTheDocument()
    expect(first).toHaveAttribute('aria-current', 'step')

    fireEvent.click(second)
    expect(second).toHaveAttribute('aria-current', 'step')
    expect(
      within(stepBody).getByText(/omnimux login --no-wait/)
    ).toBeInTheDocument()
    expect(
      within(stepBody).getByText(/omnimux login --resume <flow_id>/)
    ).toBeInTheDocument()
    expect(screen.queryByText(/export OMNIMUX_ACCESS_TOKEN=/)).toBeNull()

    fireEvent.click(third)
    expect(third).toHaveAttribute('aria-current', 'step')
    expect(within(stepBody).getByText(/omnimux doctor/)).toBeInTheDocument()
    expect(
      within(stepBody).getByText(/omnimux setup --host claude --dry-run/)
    ).toBeInTheDocument()
  })

  it('gives the Skills page target-aware installs and extra capability cards without duplicating them on CLI', () => {
    const skillsView = renderPage('skills')
    expect(screen.getByText('参考视频复刻工作流')).toBeInTheDocument()
    expect(screen.getByText('TikTok 带货图文生成器')).toBeInTheDocument()
    skillsView.unmount()

    renderPage('cli')
    expect(screen.queryByText('参考视频复刻工作流')).toBeNull()
    expect(screen.queryByText('TikTok 带货图文生成器')).toBeNull()
  })

  it('converges section responsibilities across /mcp, /cli, and /skills', () => {
    const mcpView = renderPage('mcp')
    expect(mcpView.container.querySelector('.agent-mcp-box')).not.toBeNull()
    expect(mcpView.container.querySelector('.agent-flow')).not.toBeNull()
    expect(mcpView.container.querySelector('.agent-caps')).toBeNull()
    expect(screen.queryByText('当前宿主技能目录与目标参数')).toBeNull()
    expect(screen.queryByText('omnimux doctor 检查项目')).toBeNull()
    expect(
      screen.queryByRole('tablist', {
        name: '20 项扁平技能目录（Core 9 / Library 11）',
      })
    ).toBeNull()
    const mcpBridge = mcpView.container.querySelector(
      '.agent-track-bridge'
    ) as HTMLElement
    expect(within(mcpBridge).getAllByRole('link')).toHaveLength(2)
    expect(
      within(mcpBridge).getByRole('link', { name: /命令行与环境变量/ })
    ).toHaveAttribute('href', '/zh/cli')
    expect(
      within(mcpBridge).getByRole('link', { name: /Agent 技能包/ })
    ).toHaveAttribute('href', '/zh/skills')
    mcpView.unmount()

    const cliView = renderPage('cli')
    expect(cliView.container.querySelector('.agent-mcp-box')).toBeNull()
    expect(cliView.container.querySelector('.agent-flow')).toBeNull()
    expect(cliView.container.querySelector('.agent-caps')).not.toBeNull()
    expect(screen.getByText('omnimux doctor 检查项目')).toBeInTheDocument()
    expect(
      screen.queryByRole('tablist', {
        name: '20 项扁平技能目录（Core 9 / Library 11）',
      })
    ).toBeNull()
    const cliInstall = cliView.container.querySelector(
      '.agent-install'
    ) as HTMLElement
    const cliHostTabs = within(cliInstall).getByRole('tablist', {
      name: '选择目标 Agent 宿主',
    })
    fireEvent.click(within(cliHostTabs).getByRole('tab', { name: 'Codex' }))
    expect(
      screen.getByText(/omnimux setup --host codex --dry-run/)
    ).toBeInTheDocument()
    const cliBridge = cliView.container.querySelector(
      '.agent-track-bridge'
    ) as HTMLElement
    expect(
      within(cliBridge).getByRole('link', { name: /MCP 直连协议/ })
    ).toHaveAttribute('href', '/zh/mcp')
    expect(
      within(cliBridge).getByRole('link', { name: /Agent 技能包/ })
    ).toHaveAttribute('href', '/zh/skills')
    cliView.unmount()

    const skillsView = renderPage('skills')
    expect(skillsView.container.querySelector('.agent-mcp-box')).toBeNull()
    expect(skillsView.container.querySelector('.agent-flow')).not.toBeNull()
    expect(skillsView.container.querySelector('.agent-caps')).not.toBeNull()
    expect(screen.queryByText('omnimux doctor 检查项目')).toBeNull()
    expect(
      screen.getByRole('tablist', {
        name: '20 项扁平技能目录（Core 9 / Library 11）',
      })
    ).toBeInTheDocument()
  })

  it('filters the 20-skill catalog by Core (9), Library (11), and All (20) and updates detail commands', () => {
    renderPage('skills')

    const catalogTabs = screen.getByRole('tablist', {
      name: '20 项扁平技能目录（Core 9 / Library 11）',
    })
    fireEvent.click(
      within(catalogTabs).getByRole('tab', { name: /Library 按需扩展/ })
    )
    expect(
      screen.getByRole('button', { name: /infographic/ })
    ).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /infographic/ }))
    expect(
      screen.getByText(
        'omnimux skill install --user --target claude --only infographic'
      )
    ).toBeInTheDocument()

    fireEvent.click(within(catalogTabs).getByRole('tab', { name: /全部技能/ }))
    expect(screen.getByText('omnimux-research')).toBeInTheDocument()
  })

  it('switches interactive scenario cases in AgentTry and shows real CLI traces', () => {
    const view = renderPage('cli')
    const chatBox = view.container.querySelector('.agent-chat') as HTMLElement
    expect(chatBox).not.toBeNull()
    expect(
      within(chatBox).getAllByText(
        new RegExp(EXAMPLE_TIKTOK_URL.replaceAll(/[.*+?^${}()|[\]\\]/g, '\\$&'))
      ).length
    ).toBeGreaterThanOrEqual(2)
    expect(
      within(chatBox).getByText(/--output \.\/ref\.mp4/)
    ).toBeInTheDocument()

    const tryTabs = screen.getByRole('tablist', { name: '命令实战演示' })
    fireEvent.click(
      within(tryTabs).getByRole('tab', { name: /数字人造型与高清超分/ })
    )
    expect(
      within(chatBox).getByText(
        /video inspect --video \.\/clip\.mp4 --mode motion/
      )
    ).toBeInTheDocument()
    expect(
      within(chatBox).getByText(
        /--media-type video --source-task tsk_102 --request-id upscale-001/
      )
    ).toBeInTheDocument()
  })

  it('links each Agent page to its sibling, /agents.md, and language mirror', () => {
    renderPage('cli')
    const tabs = screen.getByRole('navigation', { name: 'Agent 入口切换' })
    expect(within(tabs).getByRole('link', { name: 'MCP' })).toHaveAttribute(
      'href',
      '/zh/mcp'
    )
    expect(within(tabs).getByRole('link', { name: 'CLI' })).toHaveAttribute(
      'href',
      '/zh/cli'
    )
    expect(within(tabs).getByRole('link', { name: 'Skills' })).toHaveAttribute(
      'href',
      '/zh/skills'
    )
    expect(
      screen.getByRole('link', { name: '查看 agents.md' })
    ).toHaveAttribute('href', '/agents.md')
  })

  it('renders interactive MCP remote HTTP, local stdio, toolset slicing, and read-only filter on /mcp', () => {
    const view = renderPage('mcp', 'en')
    const installCard = view.container.querySelector(
      '.agent-install'
    ) as HTMLElement
    expect(installCard).not.toBeNull()

    // Step 0 on /mcp shows host-native HTTP OAuth commands or local stdio setup
    expect(
      within(installCard).getByText(
        'claude mcp add --transport http --scope user omnimux https://omnimux.ai/api/mcp'
      )
    ).toBeInTheDocument()

    const hostTabs = within(installCard).getByRole('tablist', {
      name: 'Choose local Agent host',
    })
    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'Codex' }))
    expect(
      within(installCard).getByText(
        /codex mcp add omnimux --url https:\/\/omnimux\.ai\/api\/mcp/
      )
    ).toBeInTheDocument()

    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'Cursor' }))
    expect(
      within(installCard).getByText(/"url": "https:\/\/omnimux\.ai\/api\/mcp"/)
    ).toBeInTheDocument()

    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'WorkBuddy' }))
    expect(
      within(installCard).getByText(/omnimux setup --host workbuddy --yes/)
    ).toBeInTheDocument()

    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'Custom --dir' }))
    expect(
      within(installCard).getByText('npx -y @omnimux/cli mcp serve')
    ).toBeInTheDocument()

    // Step 2 verifies host-appropriate tool inspection commands
    const rail = screen.getByRole('tablist', { name: 'Setup' })
    fireEvent.click(
      within(rail).getByRole('tab', { name: /Verify active tools/ })
    )
    expect(
      within(installCard).getByText(/omnimux mcp tools --read-only/)
    ).toBeInTheDocument()
    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'WorkBuddy' }))
    expect(
      within(installCard).getByText(/omnimux setup check/)
    ).toBeInTheDocument()
    fireEvent.click(within(hostTabs).getByRole('tab', { name: 'Claude Code' }))
    expect(
      within(installCard).getByText(/claude mcp get omnimux/)
    ).toBeInTheDocument()

    const mcpBox = view.container.querySelector('.agent-mcp-box') as HTMLElement
    expect(mcpBox).not.toBeNull()

    expect(
      within(mcpBox).getByText('https://omnimux.ai/api/mcp')
    ).toBeInTheDocument()
    expect(within(mcpBox).getByText('Active tools: 14')).toBeInTheDocument()
    expect(AGENT_MCP_TOOLSET_IDS).toHaveLength(7)
    expect(AGENT_MCP_TOOLS).toHaveLength(14)

    for (const tool of AGENT_MCP_TOOLS) {
      expect(within(mcpBox).getByText(tool.name)).toBeInTheDocument()
    }

    // Filter by social toolset in remote HTTP mode
    fireEvent.click(within(mcpBox).getByRole('button', { name: 'social' }))
    expect(
      within(mcpBox).getByText('https://omnimux.ai/api/mcp?toolsets=social')
    ).toBeInTheDocument()
    expect(within(mcpBox).getByText('Active tools: 2')).toBeInTheDocument()

    // Toggle Read-only tools filter in remote HTTP mode
    const readOnlyButton = within(mcpBox).getByRole('button', {
      name: 'Read-only tools only',
    })
    fireEvent.click(readOnlyButton)
    expect(within(mcpBox).getByText('Active tools: 1')).toBeInTheDocument()
    expect(
      within(mcpBox).getByText('omnimux_social_accounts')
    ).toBeInTheDocument()
    expect(within(mcpBox).queryByText('omnimux_social_post')).toBeNull()
    expect(
      within(mcpBox).getByText(/oauth scopes selected on \/oauth\/consent/i)
    ).toBeInTheDocument()

    // Switch to Local Stdio Bridge: displays 9 stdio toolset pills + 18 curated domain tools
    // (12 with --read-only), standalone assets tools, opt-in hosted group, and --surface full toggle.
    fireEvent.click(
      within(mcpBox).getByRole('tab', { name: 'Local Stdio Bridge' })
    )
    expect(AGENT_STDIO_TOOLSET_IDS).toHaveLength(9)
    expect(AGENT_STDIO_TOOLS).toHaveLength(20)

    const stdioSnippetPre = within(mcpBox)
      .getByText(/"mcp"[\s\S]*"serve"/)
      .closest('pre') as HTMLElement
    expect(stdioSnippetPre).not.toBeNull()
    expect(stdioSnippetPre.textContent).not.toContain('--toolsets')
    expect(within(mcpBox).getByText(/"--read-only"/)).toBeInTheDocument()
    expect(within(mcpBox).getByText('Active tools: 12')).toBeInTheDocument()
    expect(
      within(mcpBox).getByText('omnimux mcp tools --read-only')
    ).toBeInTheDocument()
    expect(
      within(mcpBox).getByRole('link', { name: 'Manage console keys' })
    ).toHaveAttribute('href', '/keys')

    // Turn off read-only in stdio mode -> full 18 default curated tools
    fireEvent.click(readOnlyButton)
    expect(within(mcpBox).queryByText(/"--read-only"/)).toBeNull()
    expect(within(mcpBox).getByText('Active tools: 18')).toBeInTheDocument()
    expect(within(mcpBox).getByText('omnimux mcp tools')).toBeInTheDocument()
    expect(within(mcpBox).queryByText('omnimux_hosted_read')).toBeNull()

    // Slice to standalone Asset Library toolset (3 read-only tools)
    fireEvent.click(
      within(mcpBox).getByRole('button', { name: 'Asset Library' })
    )
    expect(within(mcpBox).getByText('Active tools: 3')).toBeInTheDocument()
    expect(
      within(mcpBox).getByText('omnimux_assets_catalog')
    ).toBeInTheDocument()
    expect(within(mcpBox).getByText('omnimux_assets_list')).toBeInTheDocument()
    expect(
      within(mcpBox).getByText('omnimux_assets_resolve')
    ).toBeInTheDocument()
    expect(
      within(mcpBox).getByText('omnimux mcp tools --toolsets assets')
    ).toBeInTheDocument()
    expect(stdioSnippetPre.textContent).toContain('--toolsets')
    expect(stdioSnippetPre.textContent).toContain('assets')

    // Switch to opt-in Extended Hosted toolset (2 tools)
    fireEvent.click(
      within(mcpBox).getByRole('button', { name: 'Extended Hosted (opt-in)' })
    )
    expect(within(mcpBox).getByText('Active tools: 2')).toBeInTheDocument()
    expect(within(mcpBox).getByText('omnimux_hosted_read')).toBeInTheDocument()
    expect(within(mcpBox).getByText('omnimux_hosted_write')).toBeInTheDocument()
    expect(
      within(mcpBox).getByText('omnimux mcp tools --toolsets hosted')
    ).toBeInTheDocument()

    // Toggle --surface full -> adds --surface full flags and shows 80-tool cap guidance
    fireEvent.click(
      within(mcpBox).getByRole('button', {
        name: 'Include extended surface (--surface full)',
      })
    )
    expect(within(mcpBox).queryByText(/Active tools:/)).toBeNull()
    expect(
      within(mcpBox).getByText(/stay well below the 80-tool cap/i)
    ).toBeInTheDocument()
    expect(
      within(mcpBox).getByText(
        'omnimux mcp tools --surface full --toolsets hosted'
      )
    ).toBeInTheDocument()
  })

  it('renders English copy and English paths for the en locale', () => {
    renderPage('skills', 'en')
    expect(
      screen.getByRole('heading', {
        name: 'Flat official skills synced straight into your local agent',
      })
    ).toBeInTheDocument()
    const tabs = screen.getByRole('navigation', { name: 'Agent entry' })
    expect(within(tabs).getByRole('link', { name: 'CLI' })).toHaveAttribute(
      'href',
      '/cli'
    )
  })
})

describe('Agent entry pages across all six languages', () => {
  it('tracks the exact 20 skills (9 core + 11 library)', () => {
    expect(AGENT_SKILLS).toHaveLength(20)
    expect(AGENT_SKILLS.filter((item) => item.tier === 'core')).toHaveLength(9)
    expect(AGENT_SKILLS.filter((item) => item.tier === 'library')).toHaveLength(
      11
    )
  })

  it.each(AGENT_LOCALES)(
    'publishes truthful copy, valid SEO head bounds, and all 20 skill summaries in %s',
    (locale) => {
      for (const kind of ['mcp', 'cli', 'skills'] as const) {
        const page = AGENT_PAGES[locale][kind]
        expect(page.path).toBe(AGENT_PATHS[locale][kind])
        expect(page.title.length).toBeGreaterThan(0)
        expect(page.title.length).toBeLessThanOrEqual(60)
        expect(Buffer.byteLength(page.title, 'utf8')).toBeLessThanOrEqual(60)
        expect(page.description.length).toBeGreaterThan(0)
        expect(page.description.length).toBeLessThanOrEqual(160)
        expect(page.h1.length).toBeGreaterThan(0)
        expect(page.steps.length).toBe(3)
        expect(page.faq.length).toBeGreaterThan(0)
        expect(page.tryCases.length).toBeGreaterThanOrEqual(3)

        for (const skill of AGENT_SKILLS) {
          expect(page.skillSummaries[skill.id]?.length).toBeGreaterThan(0)
        }
        for (const toolsetId of AGENT_MCP_TOOLSET_IDS) {
          expect(
            page.mcpSection.toolsets[toolsetId]?.summary.length
          ).toBeGreaterThan(0)
        }
        for (const tool of AGENT_MCP_TOOLS) {
          expect(page.mcpSection.tools[tool.name]?.length).toBeGreaterThan(0)
        }
        for (const toolsetId of AGENT_STDIO_TOOLSET_IDS) {
          expect(
            page.mcpSection.stdioToolsets[toolsetId]?.label.length
          ).toBeGreaterThan(0)
          expect(
            page.mcpSection.stdioToolsets[toolsetId]?.summary.length
          ).toBeGreaterThan(0)
        }
        for (const tool of AGENT_STDIO_TOOLS) {
          expect(page.mcpSection.stdioTools[tool.name]?.length).toBeGreaterThan(
            0
          )
        }
        expect(page.mcpSection.stdioAllToolsets.length).toBeGreaterThan(0)
        expect(page.mcpSection.stdioSurfaceFullToggle.length).toBeGreaterThan(0)
        expect(page.mcpSection.stdioFullSurfaceNote.length).toBeGreaterThan(0)
        expect(page.trackBridge.label.length).toBeGreaterThan(0)
        expect(page.trackBridge.links).toHaveLength(2)
        for (const link of page.trackBridge.links) {
          expect(link.kind).not.toBe(kind)
          expect(link.title.length).toBeGreaterThan(0)
          expect(link.summary.length).toBeGreaterThan(0)
        }
        expect(page.mcpSection.stdioInspectLabel.length).toBeGreaterThan(0)
        expect(page.mcpSection.stdioAuthHint.length).toBeGreaterThan(0)
        expect(page.mcpSection.keysLinkLabel.length).toBeGreaterThan(0)
        expect(page.mcpSection.stdioToolsetNote).toContain('omnimux://skills/*')
        expect(page.mcpSection.stdioToolsetNote).toContain('--read-only')
        expect(page.mcpSection.stdioToolsetNote).toContain('?toolsets=')

        const serialized = JSON.stringify(page)
        expect(serialized).not.toContain('\u00b7')
        expect(serialized).not.toContain('sk-xxx')
        expect(serialized).not.toContain('fediukstore')
        expect(serialized).not.toContain('7611537882628607263')
        expect(serialized).not.toContain('<session_id>')
        expect(serialized).not.toContain('-o ./ref.mp4')
        expect(serialized).not.toContain('--account ')
        expect(serialized).not.toContain('--video-id')
        expect(serialized).not.toContain('--character char_studio_01')
        expect(serialized).not.toContain('~/.workbuddy/skills/')
        expect(serialized).not.toMatch(
          /去水印|去字幕|無浮水印|ウォーターマーク|透かしを消す|marca de agua|tanda air|Remove subtitles|Remove watermark|Quitar subtítulos|Hapus subtitle/i
        )
        expect(serialized).not.toMatch(
          /\bScheduled\b|定时发布|定時發布|予約投稿|programados|terjadwal|@shopwave|@dailycarry/i
        )
        if (kind === 'mcp') {
          expect(page.steps[1].command).toContain('/oauth/consent')
          expect(
            page.faq.some((item) =>
              item.a.includes('https://omnimux.ai/api/mcp')
            )
          ).toBe(true)
        } else {
          expect(page.steps[1].command).toContain('--resume <flow_id>')
        }
        expect(page.tryCases[1].trace).toContain(
          '--media-type video --source-task'
        )
        expect(page.tryCases[2].trace).toContain('--accounts 12')
      }
    }
  )

  it('gives every language its own URL so no two pages share a canonical', () => {
    const seen = new Set<string>()
    for (const locale of AGENT_LOCALES) {
      for (const kind of ['mcp', 'cli', 'skills'] as const) {
        const path = AGENT_PATHS[locale][kind]
        expect(seen.has(path)).toBe(false)
        seen.add(path)
      }
    }
    expect(seen.size).toBe(AGENT_LOCALES.length * 3)
  })

  it('keeps the primary npm install command consistent across languages', () => {
    for (const locale of AGENT_LOCALES) {
      expect(AGENT_PAGES[locale].cli.steps[0].command).toBe(
        'npm install -g @omnimux/cli'
      )
      expect(AGENT_PAGES[locale].skills.steps[0].command).toBe(
        'npm install -g @omnimux/cli && omnimux skill install --user --target claude'
      )
    }
  })

  it('carries the Skills-only cards in every language', () => {
    for (const locale of AGENT_LOCALES) {
      const cli = AGENT_PAGES[locale].cli.cards.length
      const skills = AGENT_PAGES[locale].skills.cards.length
      expect(skills).toBe(cli + 2)
    }
  })

  it('renders Japanese copy and its own sibling paths', () => {
    renderPage('cli', 'ja')
    expect(
      screen.getByRole('heading', {
        name: '調査、デジタル人物、TikTok 連携を 1 つの CLI から',
      })
    ).toBeInTheDocument()
    const tabs = screen.getByRole('navigation', { name: 'Agent の入口' })
    expect(within(tabs).getByRole('link', { name: 'CLI' })).toHaveAttribute(
      'href',
      '/ja/cli'
    )
    expect(within(tabs).getByRole('link', { name: 'Skills' })).toHaveAttribute(
      'href',
      '/ja/skills'
    )
  })

  it('renders Traditional Chinese copy with its own sibling paths', () => {
    renderPage('skills', 'zh-TW')
    expect(
      screen.getByRole('heading', {
        name: '一套扁平官方 Skills，直接裝進你的本機 Agent',
      })
    ).toBeInTheDocument()
    const tabs = screen.getByRole('navigation', { name: 'Agent 入口切換' })
    expect(within(tabs).getByRole('link', { name: 'CLI' })).toHaveAttribute(
      'href',
      '/zh-tw/cli'
    )
  })

  it.each([
    [
      'es',
      'Una CLI unificada para investigación, estudio IA y TikTok',
      '/es/cli',
    ],
    [
      'id',
      'Satu pintu terminal untuk riset, studio AI, dan kirim ke TikTok',
      '/id/cli',
    ],
  ] as const)('renders the %s hero and its own path', (locale, h1, path) => {
    renderPage('cli', locale)
    expect(screen.getByRole('heading', { name: h1 })).toBeInTheDocument()
    const tabs = screen.getByRole('navigation', {
      name: /Entrada del Agent|Masuk Agent/,
    })
    expect(within(tabs).getByRole('link', { name: 'CLI' })).toHaveAttribute(
      'href',
      path
    )
  })

  it('sets zh-Hans root lang and leaves outbound document.title intact on unmount', () => {
    document.documentElement.lang = 'en'
    document.title = 'Initial'
    const { unmount } = renderPage('cli', 'zh-CN')
    expect(document.documentElement.lang).toBe('zh-Hans')
    document.title = 'OmniMux Pricing'
    unmount()
    expect(document.title).toBe('OmniMux Pricing')
    expect(document.documentElement.lang).toBe('en')
  })
})
