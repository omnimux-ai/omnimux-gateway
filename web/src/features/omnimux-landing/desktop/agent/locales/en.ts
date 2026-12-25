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
// fork: English copy for the Agent entry pages aligned with cli/README.md and shipped routes.

import {
  AGENT_PATHS,
  EXAMPLE_TIKTOK_URL,
  type AgentCard,
  type AgentDoctorCheckRow,
  type AgentPageContent,
  type AgentSkillId,
  type AgentStep,
  type AgentTryCase,
} from '../content'

const CLI_STEPS: AgentStep[] = [
  {
    title: 'Install the CLI',
    command: 'npm install -g @omnimux/cli',
    body: 'Install via npm to include the full skills catalog. Standalone binaries via curl -fsSL https://omnimux.ai/install.sh | bash omit skill/.',
  },
  {
    title: 'Sign in with split-flow auth',
    command:
      'omnimux login --no-wait\n# Approve in browser, then finish:\nomnimux login --resume <flow_id>',
    body: 'Device login stores an account PAT (pat_...). Console tokens can also be managed on the keys page.',
    action: { label: 'Manage console keys', href: '/keys' },
  },
  {
    title: 'Verify with doctor and setup',
    command: 'omnimux doctor\nomnimux setup --host claude --dry-run',
    body: 'Audit install channel, PAT format, skill symlinks, and gateway auth, then preview host MCP config.',
  },
]

const SKILL_STEP: AgentStep = {
  title: 'Install Core skills',
  command:
    'npm install -g @omnimux/cli && omnimux skill install --user --target claude',
  body: 'Installs 9 Core skills into your chosen host directory by default. Add --profile all for all 20 skills.',
}

const CORE_CARDS: AgentCard[] = [
  {
    title: 'Research & 8-platform video extract',
    body: 'Query 7-platform creator metrics and extract playable MP4 clips across 8 platforms.',
    mock: {
      type: 'checklist',
      rows: [
        { label: 'Research platforms', value: 'yt tt rd x xhs dy ig' },
        { label: 'Video extraction', value: '8 platforms playable MP4' },
        { label: 'Timestamps', value: '0:02 / 0:11 / 0:24' },
        { label: 'Output check', value: 'H.264 Ready', accent: true },
      ],
    },
  },
  {
    title: 'Generate short videos',
    body: 'Turn a script or storyboard brief into a spec-checked short product video.',
    mock: {
      type: 'prompt',
      text: 'Generate a 30s TikTok product video from storyboard…',
      icon: 'video',
    },
  },
  {
    title: 'Generate AI images',
    body: 'Create commerce visuals and product posters with idempotent >=8-char request IDs.',
    mock: {
      type: 'prompt',
      text: 'Studio skincare serum photo, clean lighting…',
      icon: 'img',
    },
  },
  {
    title: 'AI Influencer Studio',
    body: 'Run character design, outfit styling, talking-head video, and video inspect checks.',
    mock: { type: 'voice' },
  },
  {
    title: 'Video upscale & inspect',
    body: 'Inspect source footage clarity and run HD upscale into publish-ready resolution.',
    mock: { type: 'chips', chips: ['video inspect', 'styling', 'HD upscale'] },
  },
  {
    title: 'TikTok Direct & Inspiration',
    body: 'Check tiktok_direct seat quota, upload inbox drafts, and publish Inspiration links.',
    mock: {
      type: 'publish',
      rows: [
        {
          title: 'tiktok_direct seat check',
          meta: '@studio_showcase / seats_vacant: 1',
          status: 'Ready',
        },
        {
          title: 'Inspiration share link',
          meta: 'omnimux.ai/s/insp_demo01',
          status: 'Published',
        },
      ],
      chips: ['tiktok_direct drafts', 'Seat status', 'Inspiration catalog'],
    },
  },
]

const SKILL_EXTRA_CARDS: AgentCard[] = [
  {
    title: 'Reference video recreation',
    body: 'Break down the hook and pacing of a reference video, then recreate it around your product.',
    mock: {
      type: 'chips',
      chips: ['recreate analyze', 'Hook breakdown', 'Dry-run preview'],
    },
  },
  {
    title: 'TikTok carousel builder',
    body: 'Plan product covers, slide-by-slide selling points, and photo drafts for tiktok_direct.',
    mock: {
      type: 'chips',
      chips: ['Cover slide', 'Slide copy', 'Photo draft'],
    },
  },
]

const DOCTOR_CHECKS: AgentDoctorCheckRow[] = [
  {
    id: 'cli',
    status: 'pass',
    detail: 'Verifies npm global, source, or binary channel and Node runtime',
  },
  {
    id: 'auth',
    status: 'pass',
    detail: 'Checks pat_... token format and flags misplaced sk- keys',
  },
  {
    id: 'skills',
    status: 'warn',
    detail: 'Detects host drift and dangling_link broken symlinks',
  },
  {
    id: 'gateway',
    status: 'pass',
    detail: 'Probes /api/status and /api/user/self (supports --offline)',
  },
]

const SKILL_SUMMARIES: Record<AgentSkillId, string> = {
  omnimux: 'Core router, split-flow auth, tokens, doctor, setup, and stdio MCP',
  'omnimux-research':
    '7-platform metrics lookup and 8-platform playable MP4 extraction',
  'omnimux-influencer':
    'Avatar design, styling, video, HD upscale, and video inspect',
  'omnimux-social':
    'Official tiktok_direct seats, drafts, and Inspiration sharing',
  'recreate-viral-video':
    'Analyze viral clips and recreate structured product videos',
  'video-analysis': 'Extract transcripts, comments, and opening hook structure',
  'video-creation': 'Discover video models, submit generations, and poll runs',
  'image-creation': 'Discover image models and generate marketing visuals',
  'slideshow-creation': 'Plan TikTok photo carousels and creator photo drafts',
  'video-script-creation':
    'Write conversion-oriented short-video hooks and scripts',
  'video-prompt-generation':
    'Format video prompts against live model capability specs',
  'ugc-commerce-video-skill':
    'Produce consistent UGC review clips with digital personas',
  'video-storyboard':
    'Structure multi-shot visual framing and shot transitions',
  'video-storyboard-planning': 'Plan multi-scene commercial video shot lists',
  'social-card': 'Design crisp knowledge cards for social distribution',
  'image-recreation':
    'Upload reference shots and recreate studio product scenes',
  'product-image-set': 'Plan multi-scene product photography sets',
  'multi-angle-product-image': 'Generate multi-angle product detail renders',
  'a-plus-content': 'Structure e-commerce A+ visual modules and feature copy',
  infographic: 'Create high-resolution comparison charts and product callouts',
}

const TRY_CASES: AgentTryCase[] = [
  {
    label: '8-platform MP4 extract & hook analysis',
    prompt: `Extract hook transcript and save playable MP4: ${EXAMPLE_TIKTOK_URL}`,
    trace: `$ omnimux research transcript "${EXAMPLE_TIKTOK_URL}"\n$ omnimux research video \\\n  "${EXAMPLE_TIKTOK_URL}" --output ./ref.mp4\n-> Hook: Pain-point contrast (00:00 - 00:03)\n-> Video: Saved ./ref.mp4 (H.264 playable MP4)`,
  },
  {
    label: 'Influencer styling, inspect & upscale',
    prompt:
      'Inspect local clip clarity, preview outfit styling, and run HD upscale',
    trace:
      '$ omnimux influencer video inspect --video ./clip.mp4 --mode motion\n$ omnimux influencer styling create --subject ./portrait.png --template costume=costume-smart-trench:default --dry-run\n$ omnimux influencer upscale create --media-type video --source-task tsk_102 --request-id upscale-001 --yes\n-> request-id=upscale-001 (>=8 chars idempotency key accepted)',
  },
  {
    label: 'TikTok Direct seats & inbox draft',
    prompt:
      'Check available seats and send final.mp4 as a TikTok creator inbox draft',
    trace:
      '$ omnimux social seats\n-> seats_purchased: 2, seats_occupied: 1, seats_vacant: 1\n$ omnimux social post --provider tiktok_direct --accounts 12 --file ./final.mp4 --is-aigc=true --idempotency-key tt-draft-001\n-> Delivered to official TikTok creator inbox draft',
  },
  {
    label: 'Inspiration catalog query & share publish',
    prompt:
      'Browse hot public video templates and publish local output as a share link',
    trace:
      '$ omnimux inspiration public --type video --sort hot --page-size 5\n$ omnimux inspiration publish --category product-ads --title "Studio bottle" --prompt ./prompt.txt --media ./final.mp4 --expire 3days\n-> share_url: https://omnimux.ai/s/insp_demo01',
  },
]

const FAQ: { q: string; a: string }[] = [
  {
    q: 'Why install via npm instead of install.sh when using Skills?',
    a: 'npm install -g @omnimux/cli bundles all 20 flat skills (9 Core + 11 Library). Standalone binaries installed by install.sh omit the skill/ directory.',
  },
  {
    q: 'What is the difference between OMNIMUX_ACCESS_TOKEN and sk- API keys?',
    a: 'OMNIMUX_ACCESS_TOKEN expects your account PAT (pat_..., obtained via omnimux login --no-wait). Model execution sk- keys are resolved in memory by omnimux tokens.',
  },
  {
    q: 'How many skills are installed by default?',
    a: 'omnimux skill install --user --target <host> installs 9 Core skills by default to keep agent context lean. Pass --profile all for all 20 or --only <id> for specific Library packs.',
  },
  {
    q: 'What is https://omnimux.ai/agents.md?',
    a: 'A machine-first onboarding guide for AI agents. Paste that URL into Claude Code, Codex, or Cursor so your agent installs @omnimux/cli, syncs host skills, and runs omnimux doctor.',
  },
  {
    q: 'Is hosted remote MCP supported?',
    a: 'Both are live: connect zero-install OAuth 2.1 PKCE clients to https://omnimux.ai/api/mcp with ?toolsets= slicing and spend caps, or run local stdio via omnimux mcp serve.',
  },
  {
    q: 'Does it cost extra?',
    a: 'No subscription is required; the CLI, skills, and local stdio MCP add no separate fee. Usage draws from the same account balance as the console (paid trial packs and pay-per-use credits).',
  },
  {
    q: 'Which platforms, enhancements, and publishing flows are supported?',
    a: 'Research supports 7-platform creator metrics and 8-platform playable MP4 extraction; enhancement focuses on video inspect and HD upscale; TikTok workflows use official tiktok_direct seat checks and creator inbox drafts.',
  },
  {
    q: 'How do I debug installation or drift issues?',
    a: 'Run omnimux doctor to inspect CLI channel, PAT hygiene, dangling symlinks, and gateway connectivity. Run omnimux skill update --user to re-sync skills.',
  },
]

const SHELL = {
  stepLabel: 'Setup',
  hostAria: 'Choose local Agent host',
  hostCustomLabel: 'Custom --dir',
  hostPathLabel: 'Target skill directory and CLI flag',
  hostMcpLabel: 'Host Mode & Setup Guidance',
  hostMcpNotes: {
    claude:
      'Uses native HTTP OAuth 2.1 (14 tools) by default, plus optional 18-tool local stdio',
    codex:
      'Uses native codex mcp add (14 tools) by default, plus optional 18-tool local stdio',
    cursor:
      'Configure remote Streamable HTTP in mcp.json or merge local stdio safely via setup',
    workbuddy:
      'Use omnimux setup --host workbuddy for 18 curated stdio tools (under 80-tool limit) + skills',
    openclaw:
      'Best with @omnimux/cli, --target auto skills sync, and scriptable commands',
    custom:
      'Connect via https://omnimux.ai/api/mcp or run omnimux mcp serve in any project directory',
  },
  agentPromptTitle: 'Let your agent read agents.md and pick the right track',
  agentPromptTag: 'GET /agents.md',
  agentPromptTemplate:
    'Read https://omnimux.ai/agents.md and configure OmniMux for {host}: use native Remote HTTP OAuth 2.1 when supported, @omnimux/cli local stdio (18 curated tools) for desktop hosts, or CLI + Skills ({targetArg}) for terminal agents, then verify connectivity.',
  binaryNote:
    'Note: Standalone binary install.sh omits the skill/ folder; use npm install -g @omnimux/cli when installing skills.',
  tokenNote:
    'Never place a model sk- key into OMNIMUX_ACCESS_TOKEN; use omnimux login split-flow auth and verify with omnimux doctor.',
  compatTitle: 'Works across major local agents',
  compatLead:
    'Targeted installation for Claude Code, Codex, Cursor, WorkBuddy, and OpenClaw with local stdio MCP.',
  flowLabels: {
    agents: 'Your local agent',
    hub: 'OmniMux CLI / Skills',
    caps: 'Live gateway capabilities',
  },
  diagTitle: 'Diagnostics & local stdio MCP',
  diagLead:
    'Run omnimux doctor to check credentials and symlinks, or configure local stdio MCP with omnimux setup.',
  doctorTitle: 'omnimux doctor checks',
  doctorCols: { check: 'Check', status: 'Status', detail: 'What it verifies' },
  doctorChecks: DOCTOR_CHECKS,
  mcpTitle: 'Local stdio MCP setup',
  mcpLead: 'Host-specific preview and safe config commands:',
  mcpNote:
    'omnimux mcp tools --read-only excludes secret-management and recursive install leaves while exposing business tools and omnimux://skills/* resources.',
  catalogTitle: '20 flat skills (9 Core / 11 Library)',
  catalogLead:
    'Install the 9 Core skills by default without bloating context; expand selectively with --only or --profile all.',
  catalogTabs: {
    core: 'Core default (9)',
    library: 'Library on-demand (11)',
    all: 'All skills (20)',
  },
  catalogTierChips: { core: 'Core', library: 'Library' },
  catalogDetailLabels: {
    install: 'Host install command',
    cli: 'CLI command binding',
    tierCore: 'CORE (DEFAULT)',
    tierLibrary: 'LIBRARY (ON-DEMAND)',
  },
  skillSummaries: SKILL_SUMMARIES,
  coreTitle: 'Shipped capabilities',
  coreLead:
    'Accurate commands backed by live gateway endpoints: 8-platform research, Influencer Studio, upscale, tiktok_direct, and Inspiration.',
  copy: 'Copy',
  copied: 'Copied',
  kindAria: 'Agent entry',
  kindMcp: 'MCP',
  kindCli: 'CLI',
  kindSkills: 'Skills',
  mcpSection: {
    title: 'Hosted Streamable HTTP & local stdio MCP',
    lead: 'Connect zero-install clients over OAuth 2.1 PKCE (14 curated tools in 7 toolsets), or run @omnimux/cli local stdio for 18 curated domain tools and skill resources.',
    remoteTab: 'Remote HTTP (OAuth 2.1)',
    stdioTab: 'Local Stdio Bridge',
    endpointLabel: 'MCP server endpoint',
    configLabel: 'Client configuration snippet',
    stdioInspectLabel: 'Inspect local stdio CLI tools & skills',
    readOnlyFilter: 'Read-only tools only',
    allToolsets: 'All toolsets (7)',
    toolCountLabel: 'Active tools: {count}',
    readOnlyBadge: 'Read-only',
    writeBadge: 'Write / Metered',
    anyGrantScope: 'Any authenticated OAuth grant',
    stdioToolsetNote:
      'Local stdio (omnimux mcp serve) defaults to 18 curated domain tools (including omnimux_assets_catalog/list/resolve) plus omnimux://skills/* Markdown resources instead of all CLI-leaf omnimux_* tools (pass --surface full for every leaf). Both transports support toolset slicing: use --toolsets or --read-only locally, and ?toolsets= on Remote HTTP.',
    remoteReadOnlyNote:
      'Remote HTTP enforces read-only permissions through the OAuth scopes selected on /oauth/consent.',
    oauthHint:
      'Remote connections authenticate through OAuth 2.1 PKCE at /oauth/consent with configurable single-request and daily credit limits.',
    securityLinkLabel: 'Manage connected clients',
    stdioAuthHint:
      'Local stdio uses your local omnimux login PAT (OMNIMUX_ACCESS_TOKEN) rather than OAuth 2.1 browser consent.',
    keysLinkLabel: 'Manage console keys',
    toolsets: {
      account: {
        label: 'account',
        summary: 'Read account profile, wallet balance, and usage spend logs.',
      },
      media: {
        label: 'media',
        summary:
          'Discover AI models, estimate quota cost, upload assets, and poll async tasks.',
      },
      influencer: {
        label: 'influencer',
        summary:
          'List digital characters, launch creation tasks, and analyze source clips.',
      },
      inspiration: {
        label: 'inspiration',
        summary: 'Browse inspiration catalog references and creative examples.',
      },
      social: {
        label: 'social',
        summary: 'Inspect connected TikTok seats and deliver drafts or posts.',
      },
      research: {
        label: 'research',
        summary:
          'Query creator analytics, viral rankings, transcripts, and playable MP4 links.',
      },
      relay: {
        label: 'relay',
        summary:
          'Execute model relay requests billed to your bound API key or grant limit.',
      },
    },
    tools: {
      omnimux_account_info: 'Fetch account identity, tier, and credit balance.',
      omnimux_usage_logs:
        'Read recent request usage and credit consumption logs.',
      omnimux_models_list:
        'List enabled text, image, audio, and video model IDs.',
      omnimux_estimate_cost:
        'Preview estimated credit cost before running a generation.',
      omnimux_file_upload:
        'Upload source media and obtain gateway file references.',
      omnimux_task_get:
        'Poll status and outputs of an async media generation task.',
      omnimux_influencer_assets:
        'List saved AI Influencer characters and asset slots.',
      omnimux_influencer_create:
        'Start a digital character image or video creation job.',
      omnimux_influencer_analyze:
        'Analyze a reference video structure and creative traits.',
      omnimux_inspiration:
        'Search public inspiration templates and creative hooks.',
      omnimux_social_accounts:
        'List connected social publishing seats and quotas.',
      omnimux_social_post:
        'Deliver a video or photo-carousel draft to a connected TikTok inbox.',
      omnimux_research:
        'Fetch cross-platform creator metrics, transcripts, and MP4 links.',
      omnimux_relay_execute:
        'Run a metered AI model request within grant spend caps.',
    },
    stdioAllToolsets: 'Curated default (18)',
    stdioSurfaceFullToggle: 'Include extended surface (--surface full)',
    stdioFullSurfaceNote:
      'Exposes 18 focused domain tools by default so clients like WorkBuddy stay well below the 80-tool cap. Enable --surface full for all CLI leaves, or filter with --toolsets (e.g. include hosted alongside defaults).',
    stdioToolsets: {
      account: {
        label: 'Account & Models',
        summary:
          'Check account identity, credit logs, and enabled models (read-only).',
      },
      media: {
        label: 'Media & Tasks',
        summary: 'Upload local assets, poll async jobs, and read web pages.',
      },
      assets: {
        label: 'Asset Library',
        summary:
          'Browse, list, and resolve standalone creator asset entries (read-only).',
      },
      influencer: {
        label: 'AI Influencer',
        summary:
          'List character assets and trigger creation or video analysis.',
      },
      inspiration: {
        label: 'Inspiration',
        summary: 'Browse public creative hooks or publish share links.',
      },
      social: {
        label: 'TikTok Delivery',
        summary: 'Inspect tiktok_direct seats and deliver inbox drafts.',
      },
      research: {
        label: 'Creator Research',
        summary:
          'Extract 7-platform creator metrics, scripts, and 8-platform MP4s.',
      },
      relay: {
        label: 'Model Relay',
        summary: 'Execute unified AI model requests within token spend caps.',
      },
      hosted: {
        label: 'Extended Hosted (opt-in)',
        summary:
          'Filter to only these 2 opt-in hosted read/write tools via --toolsets hosted, or append ,hosted to defaults.',
      },
    },
    stdioTools: {
      omnimux_account_info:
        'Fetch account identity, tier, and credit balance (read-only).',
      omnimux_usage_logs:
        'Read recent request usage and credit consumption logs (read-only).',
      omnimux_models_list:
        'List enabled text, image, audio, and video models (read-only).',
      omnimux_file_upload:
        'Upload local media and obtain gateway file references.',
      omnimux_task_get:
        'Poll status and outputs of an async generation task (read-only).',
      omnimux_web_read:
        'Read clean web page text and metadata for context analysis (read-only).',
      omnimux_assets_catalog:
        'Inspect asset catalog categories and entry counts (read-only).',
      omnimux_assets_list:
        'List reusable local or hosted assets matching filters (read-only).',
      omnimux_assets_resolve:
        'Resolve an asset ID into downloadable references (read-only).',
      omnimux_influencer_assets:
        'List saved AI Influencer characters and asset slots (read-only).',
      omnimux_influencer_create:
        'Start a digital character image or video creation job.',
      omnimux_influencer_analyze:
        'Analyze a reference video structure and creative traits.',
      omnimux_inspiration_browse:
        'Browse public inspiration templates and hooks (read-only).',
      omnimux_inspiration_publish:
        'Publish outputs as shareable Inspiration gallery links.',
      omnimux_social_accounts:
        'List connected social publishing seats and quotas (read-only).',
      omnimux_social_post:
        'Deliver a video or photo-carousel draft to a TikTok inbox.',
      omnimux_research:
        'Fetch cross-platform creator metrics, transcripts, and MP4s (read-only).',
      omnimux_relay_execute:
        'Run a metered AI model request within grant spend caps.',
      omnimux_hosted_read:
        'Opt-in group: call extra hosted read-only operations (read-only).',
      omnimux_hosted_write:
        'Opt-in group: call extra hosted write and submit operations.',
    },
  },
  trackBridge: {
    label: 'Three converged tracks',
    links: [
      {
        kind: 'cli' as const,
        title: 'CLI & Environment (omnimux)',
        summary:
          'Use @omnimux/cli for scripted pipelines, doctor checks, and shell automation.',
      },
      {
        kind: 'skills' as const,
        title: 'Agent Skills (9 Core + 11 Library)',
        summary:
          'Sync concise workflow playbooks into local host skill directories.',
      },
    ],
  },
  ctaTitle: 'Ready to wire up your agent',
  ctaBody: 'Point your agent to /agents.md or manage console tokens.',
  ctaButton: 'Manage console keys',
  agentsGuideLabel: 'Read agents.md',
  faqTitle: 'FAQ',
}

const MCP_STEPS: AgentStep[] = [
  {
    title: 'Connect MCP endpoint or bridge',
    command:
      'claude mcp add --transport http omnimux https://omnimux.ai/api/mcp',
    body: 'Use the hosted Streamable HTTP endpoint for zero-install OAuth 2.1 clients, or run omnimux mcp serve for local stdio.',
  },
  {
    title: 'Approve scopes & spend caps',
    command: 'https://omnimux.ai/oauth/consent',
    body: 'Sign in during OAuth 2.1 PKCE login to pick exact permissions, select a billing API key, and cap per-request and daily credits.',
    action: { label: 'Connected MCP clients', href: '/security' },
  },
  {
    title: 'Verify active tools',
    command: 'claude mcp get omnimux\nomnimux mcp tools --surface curated',
    body: 'Remote HTTP serves 14 typed tools across 7 ?toolsets= groups; local stdio defaults to 18 curated domain tools plus omnimux://skills/* (--toolsets, --read-only, or --surface full).',
  },
]

export const en: Record<'mcp' | 'cli' | 'skills', AgentPageContent> = {
  mcp: {
    ...SHELL,
    agentPromptTemplate:
      'Read https://omnimux.ai/agents.md and connect {host} to OmniMux MCP: prefer native Remote HTTP OAuth 2.1 at https://omnimux.ai/api/mcp when supported, or local @omnimux/cli stdio (18 curated tools), then verify active tools.',
    path: AGENT_PATHS.en.mcp,
    title: 'OmniMux MCP | Hosted HTTP OAuth 2.1 & Local Stdio Tools',
    description:
      'Connect Claude Code, Cursor, Codex, and WorkBuddy to https://omnimux.ai/api/mcp over OAuth 2.1 PKCE (14 tools, 7 toolsets) or local omnimux mcp serve.',
    badge: 'MCP Streamable HTTP / OAuth 2.1 PKCE',
    h1: 'Connect your AI client directly over OmniMux MCP',
    subtitle:
      'Streamable HTTP with OAuth 2.1 spend caps (14 curated tools in 7 toolsets), paired with @omnimux/cli local stdio for 18 curated domain tools and skill resources.',
    compatLead:
      'Supports Claude Code, Codex, Cursor, WorkBuddy, and OpenClaw over Remote HTTP OAuth 2.1 or local stdio MCP.',
    steps: MCP_STEPS,
    hubTitle: 'OmniMux MCP',
    hubSub: 'HTTP OAuth 2.1 / Local Stdio',
    flowCaps: [
      {
        title: 'OAuth 2.1 PKCE consent',
        body: 'Scoped tokens, credit caps, and instant revoke in /security',
      },
      {
        title: 'Scoped HTTP & stdio filters',
        body: 'Filter Remote HTTP via ?toolsets= or local stdio via --toolsets, --read-only, and --surface',
      },
      {
        title: 'Cloud HTTP & local stdio',
        body: '14 OAuth tools at /api/mcp, or 18 curated tools and skills via mcp serve',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'MCP workflow traces',
    tryHeading: 'Typed tool calls with gateway-enforced spend caps',
    tryBody:
      'Preview real request flows executed through MCP tools and bounded OAuth tokens.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  cli: {
    ...SHELL,
    trackBridge: {
      label: 'Three converged tracks',
      links: [
        {
          kind: 'mcp' as const,
          title: 'MCP Protocol (14 / 18 tools)',
          summary:
            'Connect Claude Code, Codex, and WorkBuddy over Remote HTTP OAuth 2.1 or local stdio.',
        },
        {
          kind: 'skills' as const,
          title: 'Agent Skills (20 Packs)',
          summary:
            'Sync 9 Core + 11 Library flat playbooks into your local agent directory.',
        },
      ],
    },
    path: AGENT_PATHS.en.cli,
    title: 'OmniMux CLI | AI Video, Influencer & Local MCP Tool',
    description:
      'Install @omnimux/cli via npm to extract 8-platform videos, generate AI influencer clips, queue TikTok drafts, and run local stdio MCP for coding agents.',
    badge: 'Agent-First CLI v0.9 / agents.md',
    h1: 'One terminal entrypoint for research, studio, and TikTok delivery',
    subtitle:
      'Built for Claude Code, Codex, Cursor, and WorkBuddy with split-flow auth, omnimux doctor diagnostics, and 20 tiered skills.',
    steps: CLI_STEPS,
    hubTitle: 'omnimux',
    hubSub: 'npm install / doctor check',
    flowCaps: [
      {
        title: 'Research & MP4 extract',
        body: '7-platform creator metrics and 8-platform playable MP4 extraction',
      },
      {
        title: 'Influencer & upscale',
        body: 'Design, styling, video inspect, and HD video upscale',
      },
      {
        title: 'Direct drafts & Inspiration',
        body: 'tiktok_direct seat quota, inbox drafts, and Inspiration links',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'Command walkthrough',
    tryHeading: 'Real commands with live contract validation',
    tryBody:
      'Pick a workflow to inspect the CLI commands and >=8-character idempotent --request-id examples.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  skills: {
    ...SHELL,
    trackBridge: {
      label: 'Three converged tracks',
      links: [
        {
          kind: 'mcp' as const,
          title: 'MCP Protocol (14 / 18 tools)',
          summary:
            'Run zero-install Remote Streamable HTTP OAuth 2.1 or local 18-tool stdio MCP.',
        },
        {
          kind: 'cli' as const,
          title: 'CLI & Diagnostics (@omnimux/cli)',
          summary:
            'Run scripted media workflows, device auth, and omnimux doctor checks.',
        },
      ],
    },
    path: AGENT_PATHS.en.skills,
    title: 'OmniMux Skills | 9 Core & 11 Library Packs for Agents',
    description:
      'Install @omnimux/cli and sync 9 Core plus 11 Library flat skills into Claude Code, Codex, and WorkBuddy with doctor diagnostics.',
    badge: '20 Flat Skills / Multi-Host Sync',
    h1: 'Flat official skills synced straight into your local agent',
    subtitle:
      '9 Core skills install by default to keep agent prompts compact, backed by omnimux doctor symlink checks and local stdio MCP.',
    steps: [SKILL_STEP, CLI_STEPS[1], CLI_STEPS[2]],
    hubTitle: 'OmniMux Skills',
    hubSub: '9 Core / 11 Library',
    flowCaps: [
      {
        title: 'Host-targeted sync',
        body: 'Supports --target claude/codex/workbuddy and custom --dir',
      },
      {
        title: 'Core 9 + Library 11',
        body: 'Focused defaults with selective --only expansion',
      },
      {
        title: 'agents.md onboarding',
        body: 'Send /agents.md to any coding agent for self-setup',
      },
    ],
    cards: [...CORE_CARDS, ...SKILL_EXTRA_CARDS],
    tryTitle: 'Skill walkthrough',
    tryHeading: 'Share a clip or brief; your agent routes to the right skill',
    tryBody:
      'Switch workflows to preview the underlying CLI actions and dry-run previews.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
}
