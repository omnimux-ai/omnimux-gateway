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
// fork: shared shapes, paths and locale-independent data for the Agent entry
// pages (/cli, /skills and their per-language mirrors).
//
// Copy lives in ./locales/<lang>.ts so one language can be edited without
// touching the others. This module stays plain data: no React/JSX and no '@/…'
// alias imports, the same contract as tools/content.ts.

export type AgentKind = 'mcp' | 'cli' | 'skills'

/** The six languages the desktop landing page ships. */
export type AgentLocale = 'en' | 'zh-CN' | 'zh-TW' | 'ja' | 'es' | 'id'

export type AgentHostId =
  | 'claude'
  | 'codex'
  | 'cursor'
  | 'workbuddy'
  | 'openclaw'
  | 'custom'

export interface AgentHostSpec {
  id: AgentHostId
  label: string
  targetFlag: string | null
  skillPath: string
  mcpInstall: string
  mcpVerifyCommand: string
  cliInstall: string
  skillsInstall: string
  setupCommand: string
  mcpNoteKey:
    | 'claude'
    | 'codex'
    | 'cursor'
    | 'workbuddy'
    | 'openclaw'
    | 'custom'
}

export const AGENT_HOSTS: readonly AgentHostSpec[] = [
  {
    id: 'claude',
    label: 'Claude Code',
    targetFlag: 'claude',
    skillPath: '~/.claude/skills/ (--target claude)',
    mcpInstall:
      'claude mcp add --transport http --scope user omnimux https://omnimux.ai/api/mcp',
    mcpVerifyCommand:
      'claude mcp get omnimux\n# In Claude Code: run /mcp -> select omnimux -> Authenticate',
    cliInstall: 'npm install -g @omnimux/cli',
    skillsInstall:
      'npm install -g @omnimux/cli && omnimux skill install --user --target claude',
    setupCommand:
      'omnimux setup --host claude --dry-run\nomnimux setup --host claude --yes',
    mcpNoteKey: 'claude',
  },
  {
    id: 'codex',
    label: 'Codex',
    targetFlag: 'codex',
    skillPath: '~/.codex/skills/ (--target codex)',
    mcpInstall:
      'codex mcp add omnimux --url https://omnimux.ai/api/mcp\ncodex mcp login omnimux',
    mcpVerifyCommand: 'codex mcp list',
    cliInstall: 'npm install -g @omnimux/cli',
    skillsInstall:
      'npm install -g @omnimux/cli && omnimux skill install --user --target codex',
    setupCommand:
      'omnimux setup --host codex --dry-run\nomnimux mcp serve --read-only',
    mcpNoteKey: 'codex',
  },
  {
    id: 'cursor',
    label: 'Cursor',
    targetFlag: null,
    skillPath: '~/.cursor/skills/ (--dir ~/.cursor/skills)',
    mcpInstall:
      '{\n  "mcpServers": {\n    "omnimux": { "url": "https://omnimux.ai/api/mcp" }\n  }\n}',
    mcpVerifyCommand:
      '# Save in ~/.cursor/mcp.json (or .cursor/mcp.json), then sign in via OAuth',
    cliInstall: 'npm install -g @omnimux/cli',
    skillsInstall:
      'npm install -g @omnimux/cli && omnimux skill install --dir ~/.cursor/skills',
    setupCommand:
      'omnimux setup --host cursor --dry-run\nomnimux setup --host cursor --yes',
    mcpNoteKey: 'cursor',
  },
  {
    id: 'workbuddy',
    label: 'WorkBuddy',
    targetFlag: 'workbuddy',
    skillPath: '~/.workbuddy-ai/skills/ (--target workbuddy)',
    mcpInstall:
      'npm install -g @omnimux/cli && omnimux setup --host workbuddy --dry-run\nomnimux setup --host workbuddy --yes',
    mcpVerifyCommand: 'omnimux setup check\nomnimux mcp tools',
    cliInstall: 'npm install -g @omnimux/cli',
    skillsInstall:
      'npm install -g @omnimux/cli && omnimux skill install --user --target workbuddy',
    setupCommand:
      'omnimux setup --host workbuddy --dry-run\nomnimux setup --host workbuddy --yes',
    mcpNoteKey: 'workbuddy',
  },
  {
    id: 'openclaw',
    label: 'OpenClaw',
    targetFlag: 'auto',
    skillPath: '~/.agents/skills/ (--target auto)',
    mcpInstall:
      'npm install -g @omnimux/cli && omnimux skill install --user --target auto\nomnimux login --no-wait --no-open',
    mcpVerifyCommand: 'omnimux doctor\nomnimux whoami',
    cliInstall: 'npm install -g @omnimux/cli',
    skillsInstall:
      'npm install -g @omnimux/cli && omnimux skill install --user --target auto',
    setupCommand: 'omnimux setup check\nomnimux mcp tools --read-only',
    mcpNoteKey: 'openclaw',
  },
  {
    id: 'custom',
    label: 'Custom --dir',
    targetFlag: null,
    skillPath: '<path> (--dir <path>)',
    mcpInstall: 'npx -y @omnimux/cli mcp serve',
    mcpVerifyCommand: 'omnimux doctor\nomnimux mcp tools --read-only',
    cliInstall: 'npm install -g @omnimux/cli',
    skillsInstall:
      'npm install -g @omnimux/cli && omnimux skill install --dir <path>',
    setupCommand:
      'omnimux setup --print-config --host antigravity\nomnimux mcp serve',
    mcpNoteKey: 'custom',
  },
] as const

export type AgentMcpToolsetId =
  | 'account'
  | 'media'
  | 'influencer'
  | 'inspiration'
  | 'social'
  | 'research'
  | 'relay'

export type AgentMcpToolName =
  | 'omnimux_account_info'
  | 'omnimux_usage_logs'
  | 'omnimux_models_list'
  | 'omnimux_estimate_cost'
  | 'omnimux_file_upload'
  | 'omnimux_task_get'
  | 'omnimux_influencer_assets'
  | 'omnimux_influencer_create'
  | 'omnimux_influencer_analyze'
  | 'omnimux_inspiration'
  | 'omnimux_social_accounts'
  | 'omnimux_social_post'
  | 'omnimux_research'
  | 'omnimux_relay_execute'

export interface AgentMcpToolSpec {
  name: AgentMcpToolName
  toolset: AgentMcpToolsetId
  scope: string
  readOnly: boolean
}

export const AGENT_MCP_TOOLSET_IDS: readonly AgentMcpToolsetId[] = [
  'account',
  'media',
  'influencer',
  'inspiration',
  'social',
  'research',
  'relay',
] as const

export const AGENT_MCP_TOOLS: readonly AgentMcpToolSpec[] = [
  {
    name: 'omnimux_account_info',
    toolset: 'account',
    scope: 'profile:read | wallet:read',
    readOnly: true,
  },
  {
    name: 'omnimux_usage_logs',
    toolset: 'account',
    scope: 'usage:read',
    readOnly: true,
  },
  {
    name: 'omnimux_models_list',
    toolset: 'media',
    scope: '',
    readOnly: true,
  },
  {
    name: 'omnimux_estimate_cost',
    toolset: 'media',
    scope: '',
    readOnly: true,
  },
  {
    name: 'omnimux_file_upload',
    toolset: 'media',
    scope: 'files:read | files:write',
    readOnly: false,
  },
  {
    name: 'omnimux_task_get',
    toolset: 'media',
    scope: 'influencer_creation:read | model_relay:execute | social:read',
    readOnly: true,
  },
  {
    name: 'omnimux_influencer_assets',
    toolset: 'influencer',
    scope: 'influencer:read | influencer_creation:read',
    readOnly: true,
  },
  {
    name: 'omnimux_influencer_create',
    toolset: 'influencer',
    scope: 'influencer_creation:write',
    readOnly: false,
  },
  {
    name: 'omnimux_influencer_analyze',
    toolset: 'influencer',
    scope: 'influencer_creation:read | influencer_creation:write',
    readOnly: false,
  },
  {
    name: 'omnimux_inspiration',
    toolset: 'inspiration',
    scope: 'inspiration:read | inspiration:write',
    readOnly: false,
  },
  {
    name: 'omnimux_social_accounts',
    toolset: 'social',
    scope: 'social:read',
    readOnly: true,
  },
  {
    name: 'omnimux_social_post',
    toolset: 'social',
    scope: 'social:read | social:write',
    readOnly: false,
  },
  {
    name: 'omnimux_research',
    toolset: 'research',
    scope: 'research:read',
    readOnly: false,
  },
  {
    name: 'omnimux_relay_execute',
    toolset: 'relay',
    scope: 'model_relay:execute',
    readOnly: false,
  },
] as const

export type AgentStdioToolsetId = AgentMcpToolsetId | 'assets' | 'hosted'

export const AGENT_STDIO_TOOLSET_IDS: readonly AgentStdioToolsetId[] = [
  'account',
  'media',
  'assets',
  'influencer',
  'inspiration',
  'social',
  'research',
  'relay',
  'hosted',
] as const

export type AgentStdioToolName =
  | 'omnimux_account_info'
  | 'omnimux_usage_logs'
  | 'omnimux_models_list'
  | 'omnimux_file_upload'
  | 'omnimux_task_get'
  | 'omnimux_web_read'
  | 'omnimux_assets_catalog'
  | 'omnimux_assets_list'
  | 'omnimux_assets_resolve'
  | 'omnimux_influencer_assets'
  | 'omnimux_influencer_create'
  | 'omnimux_influencer_analyze'
  | 'omnimux_inspiration_browse'
  | 'omnimux_inspiration_publish'
  | 'omnimux_social_accounts'
  | 'omnimux_social_post'
  | 'omnimux_research'
  | 'omnimux_relay_execute'
  | 'omnimux_hosted_read'
  | 'omnimux_hosted_write'

export interface AgentStdioToolSpec {
  name: AgentStdioToolName
  toolset: AgentStdioToolsetId
  readOnly: boolean
  destructive?: boolean
  optIn?: boolean
}

export const AGENT_STDIO_TOOLS: readonly AgentStdioToolSpec[] = [
  { name: 'omnimux_account_info', toolset: 'account', readOnly: true },
  { name: 'omnimux_usage_logs', toolset: 'account', readOnly: true },
  { name: 'omnimux_models_list', toolset: 'media', readOnly: true },
  { name: 'omnimux_file_upload', toolset: 'media', readOnly: false },
  { name: 'omnimux_task_get', toolset: 'media', readOnly: true },
  { name: 'omnimux_web_read', toolset: 'media', readOnly: true },
  { name: 'omnimux_assets_catalog', toolset: 'assets', readOnly: true },
  { name: 'omnimux_assets_list', toolset: 'assets', readOnly: true },
  { name: 'omnimux_assets_resolve', toolset: 'assets', readOnly: true },
  { name: 'omnimux_influencer_assets', toolset: 'influencer', readOnly: true },
  {
    name: 'omnimux_influencer_create',
    toolset: 'influencer',
    readOnly: false,
    destructive: true,
  },
  {
    name: 'omnimux_influencer_analyze',
    toolset: 'influencer',
    readOnly: false,
  },
  {
    name: 'omnimux_inspiration_browse',
    toolset: 'inspiration',
    readOnly: true,
  },
  {
    name: 'omnimux_inspiration_publish',
    toolset: 'inspiration',
    readOnly: false,
  },
  { name: 'omnimux_social_accounts', toolset: 'social', readOnly: true },
  { name: 'omnimux_social_post', toolset: 'social', readOnly: false },
  { name: 'omnimux_research', toolset: 'research', readOnly: true },
  { name: 'omnimux_relay_execute', toolset: 'relay', readOnly: false },
  {
    name: 'omnimux_hosted_read',
    toolset: 'hosted',
    readOnly: true,
    optIn: true,
  },
  {
    name: 'omnimux_hosted_write',
    toolset: 'hosted',
    readOnly: false,
    destructive: true,
    optIn: true,
  },
] as const

export type AgentBrandHostId = Exclude<AgentHostId, 'custom'>

/** Compatible hosts rendered in the flow overview. */
export const AGENT_FLOW_HOSTS: readonly {
  id: AgentBrandHostId
  label: string
}[] = [
  { id: 'claude', label: 'Claude Code' },
  { id: 'codex', label: 'Codex' },
  { id: 'cursor', label: 'Cursor' },
  { id: 'workbuddy', label: 'WorkBuddy' },
  { id: 'openclaw', label: 'OpenClaw' },
] as const

export type AgentSkillTier = 'core' | 'library'

export type AgentSkillId =
  | 'omnimux'
  | 'omnimux-research'
  | 'omnimux-influencer'
  | 'omnimux-social'
  | 'recreate-viral-video'
  | 'video-analysis'
  | 'video-creation'
  | 'image-creation'
  | 'slideshow-creation'
  | 'video-script-creation'
  | 'video-prompt-generation'
  | 'ugc-commerce-video-skill'
  | 'video-storyboard'
  | 'video-storyboard-planning'
  | 'social-card'
  | 'image-recreation'
  | 'product-image-set'
  | 'multi-angle-product-image'
  | 'a-plus-content'
  | 'infographic'

export interface AgentSkillSpec {
  id: AgentSkillId
  tier: AgentSkillTier
  cliCommand: string
}

/** Exact 20-skill flat catalog shipped in @omnimux/cli/skill/manifest.json. */
export const AGENT_SKILLS: readonly AgentSkillSpec[] = [
  {
    id: 'omnimux',
    tier: 'core',
    cliCommand: 'omnimux doctor && omnimux discover',
  },
  {
    id: 'omnimux-research',
    tier: 'core',
    cliCommand: 'omnimux research transcript / search / channel / video',
  },
  {
    id: 'omnimux-influencer',
    tier: 'core',
    cliCommand:
      'omnimux influencer character / styling / video / upscale / video inspect',
  },
  {
    id: 'omnimux-social',
    tier: 'core',
    cliCommand:
      'omnimux social seats / post --provider tiktok_direct && omnimux inspiration list',
  },
  {
    id: 'recreate-viral-video',
    tier: 'core',
    cliCommand: 'omnimux influencer recreate analyze / video',
  },
  {
    id: 'video-analysis',
    tier: 'core',
    cliCommand: 'omnimux research transcript / comments',
  },
  {
    id: 'video-creation',
    tier: 'core',
    cliCommand: 'omnimux discover -q video && omnimux run <model>',
  },
  {
    id: 'image-creation',
    tier: 'core',
    cliCommand: 'omnimux discover -q image && omnimux run <model>',
  },
  {
    id: 'slideshow-creation',
    tier: 'core',
    cliCommand:
      'omnimux social post --provider tiktok_direct --accounts <id> --media <url1,url2> --photo-cover-index 0',
  },
  {
    id: 'video-script-creation',
    tier: 'library',
    cliCommand: 'omnimux research transcript && omnimux run <chat-model>',
  },
  {
    id: 'video-prompt-generation',
    tier: 'library',
    cliCommand: 'omnimux inspect <video-model>',
  },
  {
    id: 'ugc-commerce-video-skill',
    tier: 'library',
    cliCommand: 'omnimux influencer video / recreate',
  },
  {
    id: 'video-storyboard',
    tier: 'library',
    cliCommand:
      'omnimux influencer character multiview <parent_task_id> / run <model>',
  },
  {
    id: 'video-storyboard-planning',
    tier: 'library',
    cliCommand: 'omnimux discover && omnimux runs list',
  },
  {
    id: 'social-card',
    tier: 'library',
    cliCommand: 'omnimux run <image-model> --request-id social-card-01',
  },
  {
    id: 'image-recreation',
    tier: 'library',
    cliCommand: 'omnimux files upload && omnimux run <image-model>',
  },
  {
    id: 'product-image-set',
    tier: 'library',
    cliCommand: 'omnimux run <image-model> --request-id product-set-01',
  },
  {
    id: 'multi-angle-product-image',
    tier: 'library',
    cliCommand:
      'omnimux influencer character multiview <parent_task_id> / styling',
  },
  {
    id: 'a-plus-content',
    tier: 'library',
    cliCommand: 'omnimux discover -q image && omnimux files upload',
  },
  {
    id: 'infographic',
    tier: 'library',
    cliCommand: 'omnimux run <image-model> --request-id infographic-001',
  },
] as const

export function findAgentHost(hostId: AgentHostId): AgentHostSpec {
  for (const host of AGENT_HOSTS) {
    if (host.id === hostId) return host
  }
  return AGENT_HOSTS[0]
}

export function formatHostTargetArg(host: AgentHostSpec): string {
  if (host.targetFlag) {
    return `--target ${host.targetFlag}`
  }
  if (host.id === 'cursor') {
    return '--dir ~/.cursor/skills'
  }
  return '--dir <path>'
}

export function formatHostSkillInstall(
  host: AgentHostSpec,
  onlySkillId?: AgentSkillId
): string {
  if (onlySkillId) {
    if (host.targetFlag) {
      return `omnimux skill install --user --target ${host.targetFlag} --only ${onlySkillId}`
    }
    if (host.id === 'cursor') {
      return `omnimux skill install --dir ~/.cursor/skills --only ${onlySkillId}`
    }
    return `omnimux skill install --dir <path> --only ${onlySkillId}`
  }
  return host.skillsInstall
}

/** Original illustrative TikTok clip URL used across interactive examples. */
export const EXAMPLE_TIKTOK_URL =
  'https://www.tiktok.com/@studio_showcase/video/7100000000123'

/** The three installation steps share one shape on both pages. */
export interface AgentStep {
  title: string
  /** One-line hint under the command. */
  body: string
  /** Copyable command; rendered in a mono block with a copy button. */
  command?: string
  /** Optional link button under the step description. */
  action?: { label: string; href: string }
}

/** Waveform bars for the avatar card; static, so it carries no state. */
export const AGENT_VOICE_BARS = [
  { id: 'b1', height: 10 },
  { id: 'b2', height: 18 },
  { id: 'b3', height: 26 },
  { id: 'b4', height: 14 },
  { id: 'b5', height: 22 },
  { id: 'b6', height: 30 },
  { id: 'b7', height: 12 },
  { id: 'b8', height: 20 },
  { id: 'b9', height: 8 },
  { id: 'b10', height: 16 },
  { id: 'b11', height: 24 },
  { id: 'b12', height: 12 },
]

/**
 * A capability card's preview. Each variant is a small DOM mock of the real
 * product surface; `type` selects the renderer in agent-cards.tsx.
 */
export type AgentMock =
  | {
      type: 'checklist'
      rows: { label: string; value: string; accent?: boolean }[]
    }
  | { type: 'prompt'; text: string; icon: 'video' | 'img' }
  | { type: 'voice' }
  | { type: 'chips'; chips: string[] }
  | {
      type: 'publish'
      rows: {
        title: string
        meta: string
        status: string
        tone?: 'ok' | 'busy'
      }[]
      chips: string[]
    }

export interface AgentCard {
  title: string
  body: string
  mock: AgentMock
}

export interface AgentDoctorCheckRow {
  id: 'cli' | 'auth' | 'skills' | 'gateway'
  status: 'pass' | 'warn'
  detail: string
}

export interface AgentTryCase {
  label: string
  prompt: string
  trace: string
}

export interface AgentTrackBridgeItem {
  kind: AgentKind
  title: string
  summary: string
}

export interface AgentTrackBridge {
  label: string
  links: readonly AgentTrackBridgeItem[]
}

export interface AgentMcpSectionContent {
  title: string
  lead: string
  remoteTab: string
  stdioTab: string
  endpointLabel: string
  configLabel: string
  stdioInspectLabel: string
  readOnlyFilter: string
  allToolsets: string
  stdioAllToolsets: string
  stdioSurfaceFullToggle: string
  stdioFullSurfaceNote: string
  toolCountLabel: string
  readOnlyBadge: string
  writeBadge: string
  anyGrantScope: string
  stdioToolsetNote: string
  remoteReadOnlyNote: string
  oauthHint: string
  securityLinkLabel: string
  stdioAuthHint: string
  keysLinkLabel: string
  toolsets: Record<AgentMcpToolsetId, { label: string; summary: string }>
  tools: Record<AgentMcpToolName, string>
  stdioToolsets: Record<AgentStdioToolsetId, { label: string; summary: string }>
  stdioTools: Record<AgentStdioToolName, string>
}

export interface AgentPageContent {
  path: string
  /** SEO <title>. */
  title: string
  /** SEO meta description. */
  description: string
  badge: string
  h1: string
  subtitle: string
  steps: AgentStep[]
  stepLabel: string
  hostAria: string
  hostCustomLabel: string
  hostPathLabel: string
  hostMcpLabel: string
  hostMcpNotes: Record<AgentHostSpec['mcpNoteKey'], string>
  agentPromptTitle: string
  agentPromptTag: string
  /** Template supporting {host} and {targetArg} placeholders. */
  agentPromptTemplate: string
  binaryNote: string
  tokenNote: string
  compatTitle: string
  compatLead: string
  /** Column captions under the flow diagram. */
  flowLabels: { agents: string; hub: string; caps: string }
  hubTitle: string
  hubSub: string
  flowCaps: { title: string; body: string }[]
  diagTitle: string
  diagLead: string
  doctorTitle: string
  doctorCols: { check: string; status: string; detail: string }
  doctorChecks: AgentDoctorCheckRow[]
  mcpTitle: string
  mcpLead: string
  mcpNote: string
  mcpSection: AgentMcpSectionContent
  catalogTitle: string
  catalogLead: string
  catalogTabs: { core: string; library: string; all: string }
  catalogTierChips: { core: string; library: string }
  catalogDetailLabels: {
    install: string
    cli: string
    tierCore: string
    tierLibrary: string
  }
  skillSummaries: Record<AgentSkillId, string>
  coreTitle: string
  coreLead: string
  cards: AgentCard[]
  tryTitle: string
  tryHeading: string
  tryBody: string
  tryCases: AgentTryCase[]
  faqTitle: string
  faq: { q: string; a: string }[]
  ctaTitle: string
  ctaBody: string
  ctaButton: string
  agentsGuideLabel: string
  copy: string
  copied: string
  kindAria: string
  kindMcp: string
  kindCli: string
  kindSkills: string
  trackBridge: AgentTrackBridge
}

/**
 * One URL per language, matching the landing page's own convention: English
 * sits at the root, every other language under its own prefix. `zh-CN` keeps
 * `/zh` because the TikTok tool pages already publish it.
 */
export const AGENT_PATHS: Record<AgentLocale, Record<AgentKind, string>> = {
  en: { mcp: '/mcp', cli: '/cli', skills: '/skills' },
  'zh-CN': { mcp: '/zh/mcp', cli: '/zh/cli', skills: '/zh/skills' },
  'zh-TW': { mcp: '/zh-tw/mcp', cli: '/zh-tw/cli', skills: '/zh-tw/skills' },
  ja: { mcp: '/ja/mcp', cli: '/ja/cli', skills: '/ja/skills' },
  es: { mcp: '/es/mcp', cli: '/es/cli', skills: '/es/skills' },
  id: { mcp: '/id/mcp', cli: '/id/cli', skills: '/id/skills' },
}

export const AGENT_LOCALES: AgentLocale[] = [
  'en',
  'zh-CN',
  'zh-TW',
  'ja',
  'es',
  'id',
]

/** `hreflang` and Open Graph locale for each page language. */
export const AGENT_LOCALE_TAGS: Record<
  AgentLocale,
  { hreflang: string; og: string }
> = {
  en: { hreflang: 'en', og: 'en_US' },
  'zh-CN': { hreflang: 'zh-Hans', og: 'zh_CN' },
  'zh-TW': { hreflang: 'zh-Hant', og: 'zh_TW' },
  ja: { hreflang: 'ja', og: 'ja_JP' },
  es: { hreflang: 'es', og: 'es_ES' },
  id: { hreflang: 'id', og: 'id_ID' },
}
