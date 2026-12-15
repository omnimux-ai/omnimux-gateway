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
// fork: 简体中文 Agent 入口页文案，均对齐 cli/README.md 与已上线能力。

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
    title: '安装 CLI',
    command: 'npm install -g @omnimux/cli',
    body: '推荐用 npm 安装（内置全套 Skills）；纯命令行不装 Skills 时也可用 curl -fsSL https://omnimux.ai/install.sh | bash。',
  },
  {
    title: '分流登录授权',
    command:
      'omnimux login --no-wait\n# 浏览器授权后执行：\nomnimux login --resume <flow_id>',
    body: '完成设备码授权后会写入账户 PAT 令牌；也可前往控制台生成或管理令牌。',
    action: { label: '管理控制台密钥', href: '/keys' },
  },
  {
    title: '环境体检与可选 MCP',
    command: 'omnimux doctor\nomnimux setup --host claude --dry-run',
    body: '校验安装渠道、凭证格式、Skill 同步与网关连通性，按需启用本地 Stdio MCP。',
  },
]

const SKILL_STEP: AgentStep = {
  title: '安装 Core Skills',
  command:
    'npm install -g @omnimux/cli && omnimux skill install --user --target claude',
  body: '默认安装 9 项 Core 技能到宿主目录；需要完整 20 项技能可追加 --profile all。',
}

const CORE_CARDS: AgentCard[] = [
  {
    title: '8 平台调研与视频抽取',
    body: '检索 7 平台创作者与 Hook 数据，并抽取 8 平台可播放 MP4 视频文件。',
    mock: {
      type: 'checklist',
      rows: [
        { label: '支持检索平台', value: 'yt tt rd x xhs dy ig' },
        { label: '视频抽取', value: '8 平台可播放 MP4' },
        { label: 'Hook 时间轴', value: '0:02 / 0:11 / 0:24' },
        { label: '输出校验', value: 'H.264 Ready', accent: true },
      ],
    },
  },
  {
    title: '生成短视频',
    body: '依据脚本或参考分镜，统一调用网关模型生成适配规格的短视频。',
    mock: {
      type: 'prompt',
      text: 'Generate a 30s TikTok product video from storyboard…',
      icon: 'video',
    },
  },
  {
    title: '生成 AI 图片',
    body: '批量生成电商主图、信息图与社媒创意物料，支持至少 8 位防重请求标识。',
    mock: {
      type: 'prompt',
      text: 'Studio skincare serum product shot, clean light…',
      icon: 'img',
    },
  },
  {
    title: 'AI 数字人工作室',
    body: '完成角色设计、换装造型 styling、口播视频生成与 video inspect 检测。',
    mock: { type: 'voice' },
  },
  {
    title: '视频画质超分',
    body: '对既有素材执行清晰度检查与高清超分辨率放大，输出可发布画面。',
    mock: { type: 'chips', chips: ['video inspect', 'styling', '高清超分'] },
  },
  {
    title: 'TikTok 直连投递与灵感库',
    body: '通过官方 tiktok_direct 检查绑定席位、投递收件箱草稿，并检索灵感库。',
    mock: {
      type: 'publish',
      rows: [
        {
          title: 'tiktok_direct 席位预检',
          meta: '@studio_showcase / seats_vacant: 1',
          status: 'Ready',
        },
        {
          title: 'Inspiration 分享发布',
          meta: 'omnimux.ai/s/insp_demo01',
          status: 'Published',
        },
      ],
      chips: ['tiktok_direct 草稿', '席位查询', 'Inspiration 库'],
    },
  },
]

const SKILL_EXTRA_CARDS: AgentCard[] = [
  {
    title: '参考视频复刻工作流',
    body: '先分析爆款参考片的 Hook 与分镜节奏，再结合商品图生成复刻视频。',
    mock: {
      type: 'chips',
      chips: ['recreate analyze', '结构拆解', '参数预览'],
    },
  },
  {
    title: 'TikTok 带货图文生成器',
    body: '规划图文轮播封面、分页卖点与图片资源，配合 tiktok_direct 上传草稿。',
    mock: { type: 'chips', chips: ['封面', '分页文案', '图文草稿'] },
  },
]

const DOCTOR_CHECKS: AgentDoctorCheckRow[] = [
  {
    id: 'cli',
    status: 'pass',
    detail: '检测 npm 全局、源码或二进制渠道及 Node 运行时',
  },
  {
    id: 'auth',
    status: 'pass',
    detail: '校验账户 PAT 格式，拦截误填的 sk- 模型密钥',
  },
  {
    id: 'skills',
    status: 'warn',
    detail: '扫描多宿主目录漂移与悬空软链 dangling_link',
  },
  {
    id: 'gateway',
    status: 'pass',
    detail: '探测 /api/status 与 /api/user/self（支持 --offline）',
  },
]

const SKILL_SUMMARIES: Record<AgentSkillId, string> = {
  omnimux: '总控路由与账号认证中心（login / tokens / doctor / setup / mcp）',
  'omnimux-research': '7 平台创作者数据检索与 8 平台可播放 MP4 视频抽取',
  'omnimux-influencer': '数字人建角、styling 换装、video inspect 与高清超分',
  'omnimux-social':
    '官方 tiktok_direct 席位、收件箱草稿与 Inspiration 灵感发布',
  'recreate-viral-video': '拆解爆款参考视频分镜并生成商品复刻成片',
  'video-analysis': '提取字幕转录、评论痛点与开头 3 秒 Hook 结构',
  'video-creation': '检索可用视频模型并提交生成任务与异步轮询',
  'image-creation': '检索生图模型并生成主图、海报与卖点素材',
  'slideshow-creation': '制作 TikTok 图文轮播封面、文案与图文草稿',
  'video-script-creation': '编写高转化短视频口播脚本文案与多版本开头',
  'video-prompt-generation': '对照模型能力契约编写标准化视频生成提示词',
  'ugc-commerce-video-skill': '结合数字人角色制作统一风格的 UGC 测评短片',
  'video-storyboard': '拆解多镜头画面构成与分镜切换脚本',
  'video-storyboard-planning': '规划多镜头商业短片节奏与镜头清单',
  'social-card': '设计高可读性的社媒图文知识卡片内容',
  'image-recreation': '上传本地商品参考图并进行静物场景复刻',
  'product-image-set': '规划并生成单品多场景电商套图',
  'multi-angle-product-image': '生成统一光影下的多机位商品细节展示图',
  'a-plus-content': '规划跨境商品详情页 A+ 结构与视觉配图',
  infographic: '制作清晰对比参数的产品信息图',
}

const TRY_CASES_CLI: AgentTryCase[] = [
  {
    label: '8 平台视频与 Hook 拆解',
    prompt: `用 omnimux research 提取 Hook 并保存可播放 MP4：${EXAMPLE_TIKTOK_URL}`,
    trace: `$ omnimux research transcript "${EXAMPLE_TIKTOK_URL}"\n$ omnimux research video \\\n  "${EXAMPLE_TIKTOK_URL}" --output ./ref.mp4\n-> Hook: 痛点对比 (00:00 - 00:03)\n-> Video: 已保存 ./ref.mp4 (H.264 可播放 MP4)`,
  },
  {
    label: '数字人造型与高清超分',
    prompt: '先体检参考片段清晰度，再提交人物换装造型与超分任务',
    trace:
      '$ omnimux influencer video inspect --video ./clip.mp4 --mode motion\n$ omnimux influencer styling create --subject ./portrait.png --template costume=costume-smart-trench:default --dry-run\n$ omnimux influencer upscale create --media-type video --source-task tsk_102 --request-id upscale-001 --yes\n-> request-id=upscale-001 (通过 >=8 字符防重校验)',
  },
  {
    label: 'TikTok 直连席位与草稿投递',
    prompt: '查询可用绑定席位，并将最终视频投递到官方收件箱草稿',
    trace:
      '$ omnimux social seats\n-> seats_purchased: 2, seats_occupied: 1, seats_vacant: 1\n$ omnimux social post --provider tiktok_direct --accounts 12 --file ./final.mp4 --is-aigc=true --idempotency-key tt-draft-001\n-> 已投递至 TikTok 官方创作者收件箱草稿',
  },
  {
    label: 'Inspiration 公共灵感检索与分享',
    prompt: '检索近期热门灵感模板，并把本次成片生成分享链接',
    trace:
      '$ omnimux inspiration public --type video --sort hot --page-size 5\n$ omnimux inspiration publish --category product-ads --title "Studio bottle" --prompt ./prompt.txt --media ./final.mp4 --expire 3days\n-> share_url: https://omnimux.ai/s/insp_demo01',
  },
]

const TRY_CASES_SKILLS: AgentTryCase[] = [
  TRY_CASES_CLI[0],
  TRY_CASES_CLI[1],
  TRY_CASES_CLI[2],
  TRY_CASES_CLI[3],
]

const FAQ: { q: string; a: string }[] = [
  {
    q: '为什么安装 Skills 推荐使用 npm 安装 @omnimux/cli？',
    a: '通过 npm install -g @omnimux/cli 会完整附带 20 项扁平化 Skill 目录（Core 9 项 + Library 11 项）；单文件二进制安装脚本 install.sh 不包含本地 skill/ 目录。',
  },
  {
    q: 'OMNIMUX_ACCESS_TOKEN 与模型 API Key（sk-）有什么区别？',
    a: 'OMNIMUX_ACCESS_TOKEN 应填写账户个人访问令牌 pat_...（推荐由 omnimux login --no-wait 自动获取）；调用具体模型时的 sk-... 密钥由 omnimux tokens 在内存中按需解析。',
  },
  {
    q: '默认会向 Agent 安装多少个 Skills？如何按需扩展？',
    a: '执行 omnimux skill install --user --target <host> 默认仅安装 9 项 Core 核心技能以节省上下文；如需全部 20 项可传 --profile all 或用 --only <id> 单项安装。',
  },
  {
    q: '什么是 https://omnimux.ai/agents.md？',
    a: 'agents.md 是为 AI Agent 准备的标准接入说明，直接把该链接发给 Claude Code、Codex 或 Cursor，Agent 即可按步骤完成 CLI、Skill 同步与 doctor 自检。',
  },
  {
    q: '支持远程云端 MCP 吗？',
    a: '同时支持远程托管 HTTP 与本地桥接：免安装客户端可通过 OAuth 2.1 PKCE 直连 https://omnimux.ai/api/mcp（支持 ?toolsets= 裁剪与消费限额），本地终端也可运行 omnimux mcp serve。',
  },
  {
    q: '需要额外付费吗？',
    a: '没有订阅费用，CLI、Skills 与本地 MCP 本身不额外加价，用量与网站账户余额一致（体验包需付费，按实际调用消耗积分）。',
  },
  {
    q: '目前支持哪些平台调研、视频增强与发布流程？',
    a: '支持 7 平台创作者与 Hook 指标检索及 8 平台可播放 MP4 抽取；视频增强聚焦高清超分辨率与 clarity 检测；TikTok 发布走官方 tiktok_direct 席位检查与收件箱草稿投递。',
  },
  {
    q: '安装或同步异常如何排查？',
    a: '运行 omnimux doctor 检查安装路径、令牌格式、悬空软链与网关接口；发现 Skill 目录漂移可执行 omnimux skill update --user 修复。',
  },
]

const SHELL = {
  stepLabel: '配置步骤',
  hostAria: '选择目标 Agent 宿主',
  hostCustomLabel: '自定义目录',
  hostPathLabel: '当前宿主技能目录与目标参数',
  hostMcpLabel: '适用宿主与接入方式',
  hostMcpNotes: {
    claude:
      '默认用原生 HTTP OAuth 2.1 直连云端 14 工具；也支持本地 Stdio 18 工具',
    codex:
      '默认用原生 codex mcp add 直连云端 14 工具；也支持本地 Stdio 18 工具',
    cursor:
      '支持 mcp.json 配置远程 Streamable HTTP，或用 setup 安全合并本地桥接',
    workbuddy:
      '推荐用 omnimux setup --host workbuddy 接入本地 18 工具（低于 80 工具上限）与 Skills',
    openclaw: '推荐用 @omnimux/cli 搭配 --target auto 同步 Skills 并脚本化调用',
    custom:
      '任意终端或项目可通过 https://omnimux.ai/api/mcp 或 omnimux mcp serve 接入',
  },
  agentPromptTitle: '让 Agent 读取 agents.md 自动选择接入方式',
  agentPromptTag: 'GET /agents.md',
  agentPromptTemplate:
    '请阅读 https://omnimux.ai/agents.md ，按当前宿主 {host} 选择推荐接入方式（原生客户端优先远程 Streamable HTTP，本地/桌面端用 @omnimux/cli Stdio 18 工具，终端用 CLI + Skills {targetArg}）完成配置并自检。',
  binaryNote:
    '说明：单独二进制脚本 install.sh 仅包含 CLI 可执行文件，不包含 skill/ 资源目录。',
  tokenNote:
    '注意：请勿将 sk- 模型密钥填入 OMNIMUX_ACCESS_TOKEN；账户令牌通过 omnimux login 签发并由 doctor 自动校验。',
  compatTitle: '兼容所有主流本地 Agent',
  compatLead:
    '支持 Claude Code、Codex、Cursor、WorkBuddy 与 OpenClaw，统一走扁平技能目录与本地 Stdio MCP。',
  flowLabels: {
    agents: '你的本地 AI Agent',
    hub: 'OmniMux CLI / Skills',
    caps: '真实网关与工具能力',
  },
  diagTitle: '环境体检与本地 Stdio MCP',
  diagLead:
    '先用 omnimux doctor 核对凭证与软链状态，再按需用 omnimux setup 或 mcp serve 接入本地工具。',
  doctorTitle: 'omnimux doctor 检查项目',
  doctorCols: { check: '检查项', status: '状态', detail: '核查内容' },
  doctorChecks: DOCTOR_CHECKS,
  mcpTitle: '本地 Stdio MCP 配置',
  mcpLead: '按当前所选宿主生成可预览的 MCP 接入或只读检查命令：',
  mcpNote:
    'omnimux mcp tools --read-only 会自动排除高危密钥操作与安装命令，仅暴露可执行业务工具与只读资源。',
  catalogTitle: '20 项扁平技能目录（Core 9 / Library 11）',
  catalogLead:
    '默认仅安装 9 项高频 Core 技能保持上下文精简，其余 11 项垂类创作技能可通过 --only 按需加载。',
  catalogTabs: {
    core: 'Core 默认包含 (9)',
    library: 'Library 按需扩展 (11)',
    all: '全部技能 (20)',
  },
  catalogTierChips: { core: '核心', library: '扩展' },
  catalogDetailLabels: {
    install: '当前宿主安装命令',
    cli: '对应 CLI 命令',
    tierCore: 'CORE 默认包含',
    tierLibrary: 'LIBRARY 按需扩展',
  },
  skillSummaries: SKILL_SUMMARIES,
  coreTitle: '核心能力边界',
  coreLead:
    '仅列出当前线上稳定可用且在 CLI 中具备真实契约的调研、创作、超分与社媒投递能力。',
  copy: '复制',
  copied: '已复制',
  kindAria: 'Agent 入口切换',
  kindMcp: 'MCP',
  kindCli: 'CLI',
  kindSkills: 'Skills',
  mcpSection: {
    title: '托管 Streamable HTTP 与本地 Stdio MCP',
    lead: '免安装客户端可通过 OAuth 2.1 PKCE 直连云端端点（7 组 Toolset / 14 项 OAuth 工具），本地终端亦可通过 @omnimux/cli 桥接 18 项高内聚领域工具与技能资源。',
    remoteTab: '远程 HTTP (OAuth 2.1)',
    stdioTab: '本地 Stdio 桥接',
    endpointLabel: 'MCP 服务端点',
    configLabel: '客户端配置片段',
    stdioInspectLabel: '查看本地 Stdio 工具与技能目录',
    readOnlyFilter: '仅看只读工具',
    allToolsets: '全部 Toolset (7)',
    toolCountLabel: '当前生效工具数：{count}',
    readOnlyBadge: '只读',
    writeBadge: '写入 / 计费',
    anyGrantScope: '任意已授权 OAuth 令牌',
    stdioToolsetNote:
      '本地 Stdio（omnimux mcp serve）默认收敛为 18 项高内聚领域工具（保留 omnimux_assets_catalog/list/resolve）与 omnimux://skills/* 资源，并支持 --toolsets 与 --read-only（需全量叶子工具可传 --surface full）；远程 HTTP 端点通过 ?toolsets= 分片 14 项 OAuth 工具。',
    remoteReadOnlyNote:
      '远程 HTTP 通过 /oauth/consent 勾选的只读 Scope 控制写入权限；预览列表已按当前条件过滤。',
    oauthHint:
      '远程接入在 /oauth/consent 完成 OAuth 2.1 PKCE 授权，可自定义单次与每日积分上限，并在安全中心随时撤销。',
    securityLinkLabel: '管理已授权 MCP 客户端',
    stdioAuthHint:
      '本地 Stdio 使用本机 omnimux login 签发的账户 PAT（OMNIMUX_ACCESS_TOKEN），无需浏览器 OAuth 授权流程。',
    keysLinkLabel: '管理控制台密钥',
    toolsets: {
      account: {
        label: 'account',
        summary: '读取账户档案、钱包积分余额与近期用量账单日志。',
      },
      media: {
        label: 'media',
        summary: '检索可用模型目录、预估消耗积分、上传素材并轮询异步任务。',
      },
      influencer: {
        label: 'influencer',
        summary: '读取数字人资产、发起角色/视频生成任务并分析参考视频。',
      },
      inspiration: {
        label: 'inspiration',
        summary: '检索并浏览公共灵感广场模板与爆款创作案例。',
      },
      social: {
        label: 'social',
        summary: '读取已绑定 TikTok 席位状态并投递视频或图文草稿。',
      },
      research: {
        label: 'research',
        summary: '查询多平台创作者数据、热门榜、视频文案与可播放 MP4 链接。',
      },
      relay: {
        label: 'relay',
        summary: '在授权限额与绑定 API Key 约束下直接转发模型推理请求。',
      },
    },
    tools: {
      omnimux_account_info: '读取账户基本信息、等级配额与积分余额。',
      omnimux_usage_logs: '查询近期请求明细与积分消耗记录。',
      omnimux_models_list: '列出当前已启用的文本、图片、音频与视频模型。',
      omnimux_estimate_cost: '在执行生成前预估所需积分额度。',
      omnimux_file_upload: '上传源媒体素材并获取网关内部文件引用。',
      omnimux_task_get: '轮询异步媒体生成任务状态与结果。',
      omnimux_influencer_assets: '读取已保存的数字人形象资产与槽位信息。',
      omnimux_influencer_create: '发起数字人图片、换装或口播视频创作任务。',
      omnimux_influencer_analyze: '解析参考视频的镜头结构与创意特征。',
      omnimux_inspiration: '搜索公开灵感模板与参考脚本案例。',
      omnimux_social_accounts: '查询已授权的社媒账号席位与日限额。',
      omnimux_social_post: '向已连接的 TikTok 席位投递视频或图文收件箱草稿。',
      omnimux_research: '跨平台检索创作者数据、字幕转录与可播放 MP4 链接。',
      omnimux_relay_execute: '在消费限额内调用网关统一 AI 模型中继。',
    },
    stdioAllToolsets: '默认精简 (18)',
    stdioSurfaceFullToggle: '包含扩展命令 (--surface full)',
    stdioFullSurfaceNote:
      '默认仅暴露 18 项高内聚业务工具，避免触发部分客户端（如 WorkBuddy 80 工具）上限；需全量命令可开启 --surface full，或用 --toolsets 按需单选或组合（如将 hosted 拼入默认列表）。',
    stdioToolsets: {
      account: {
        label: '账户与模型',
        summary: '查看余额、用量日志与可用模型列表（只读）。',
      },
      media: {
        label: '素材与任务',
        summary: '上传本地文件、查询异步任务并读取网页。',
      },
      assets: {
        label: '资产库',
        summary: '独立检索、浏览并解析创作者与素材库条目（只读）。',
      },
      influencer: {
        label: 'AI 数字人',
        summary: '读取数字人资产，发起创作或分析任务。',
      },
      inspiration: {
        label: '灵感案例',
        summary: '浏览行业灵感案例，或发布公开分享页。',
      },
      social: {
        label: 'TikTok 投递',
        summary: '查询绑定席位并向 TikTok 收件箱上传草稿。',
      },
      research: {
        label: '多平台调研',
        summary: '读取 7 平台创作者指标、逐字稿与 8 平台可播放 MP4 直链。',
      },
      relay: {
        label: '模型中继',
        summary: '按当前 OAuth 授权或 PAT 配额执行网关模型推理。',
      },
      hosted: {
        label: '扩展云端组 (可选)',
        summary:
          '传入 --toolsets hosted 时仅暴露这 2 项扩展工具；若需与默认工具共用，请逗号拼接各组或使用 --surface full。',
      },
    },
    stdioTools: {
      omnimux_account_info: '获取当前登录身份、等级与剩余点数（只读）。',
      omnimux_usage_logs: '查询近期消费流水与请求消耗（只读）。',
      omnimux_models_list: '列出所有已启用文本、图片、音视频模型（只读）。',
      omnimux_file_upload: '上传本地媒体素材并获取网关文件引用。',
      omnimux_task_get: '轮询异步图片、数字人或超分任务状态（只读）。',
      omnimux_web_read: '抓取网页正文与结构化摘要用于上下文分析（只读）。',
      omnimux_assets_catalog: '列出可用资产目录分类与数量概览（只读）。',
      omnimux_assets_list: '按条件筛选本地或云端可复用资产（只读）。',
      omnimux_assets_resolve: '解析指定资产 ID 的详情与可用文件引用（只读）。',
      omnimux_influencer_assets: '查看已创建的 AI 数字人形象资产（只读）。',
      omnimux_influencer_create: '提交 AI 数字人形象、换装与口播创作任务。',
      omnimux_influencer_analyze: '解析参考爆款视频的节奏、镜头与结构。',
      omnimux_inspiration_browse: '浏览官方与社区沉淀的创作灵感库（只读）。',
      omnimux_inspiration_publish:
        '将作品成果发布为可分享的 Inspiration 链接。',
      omnimux_social_accounts: '检查已绑定的 TikTok 席位与余量（只读）。',
      omnimux_social_post: '向 TikTok 官方收件箱投递视频或图文草稿。',
      omnimux_research: '抽取跨平台创作者主页数据、字幕与播放地址（只读）。',
      omnimux_relay_execute: '按网关统一接口与限额调用上游大模型。',
      omnimux_hosted_read: '可选扩展组：调用额外的托管只读检索能力（只读）。',
      omnimux_hosted_write: '可选扩展组：调用额外的托管写入与提交能力。',
    },
  },
  trackBridge: {
    label: '三轨分工入口',
    links: [
      {
        kind: 'cli' as const,
        title: '命令行与环境变量 (CLI)',
        summary: '用 @omnimux/cli 跑批处理、omnimux doctor 自检与 CI 脚本。',
      },
      {
        kind: 'skills' as const,
        title: 'Agent 技能包 (20 Skills)',
        summary: '用 Core 9 + Library 11 按需同步工作流指令与本地记忆。',
      },
    ],
  },
  ctaTitle: '准备好接管工作流了吗',
  ctaBody: '直接读取标准 agents.md 接入指南，或在控制台管理账户访问令牌。',
  ctaButton: '管理控制台密钥',
  agentsGuideLabel: '查看 agents.md',
  faqTitle: '常见问题',
}

const MCP_STEPS: AgentStep[] = [
  {
    title: '连接云端端点或本地桥接',
    command:
      'claude mcp add --transport http omnimux https://omnimux.ai/api/mcp',
    body: '支持 Streamable HTTP 的客户端可免安装直连；也可通过 @omnimux/cli 运行 omnimux mcp serve。',
  },
  {
    title: '浏览器确认权限与花费限额',
    command: 'https://omnimux.ai/oauth/consent',
    body: '在 OAuth 2.1 PKCE 授权页精细勾选 14 项权限范围、绑定计费 API Key 并设置单次与每日消费上限。',
    action: { label: '已授权客户端管理', href: '/security' },
  },
  {
    title: '验证工具与作用域',
    command: 'claude mcp get omnimux\nomnimux mcp tools --surface curated',
    body: '远程 HTTP 在 7 组 ?toolsets= 下提供 14 项强类型工具；本地 Stdio 默认暴露 18 项高内聚领域工具与 omnimux://skills/*（支持 --toolsets、--read-only 与 --surface full）。',
  },
]

export const zhCN: Record<'mcp' | 'cli' | 'skills', AgentPageContent> = {
  mcp: {
    ...SHELL,
    agentPromptTemplate:
      '请阅读 https://omnimux.ai/agents.md ，将当前 {host} 接入 OmniMux MCP（支持 HTTP OAuth 2.1 时直连 https://omnimux.ai/api/mcp，否则用 @omnimux/cli 配置本地 Stdio 18 工具）并验证工具列表可用。',
    path: AGENT_PATHS['zh-CN'].mcp,
    title: 'OmniMux MCP | 云端 Streamable HTTP 与本地 Stdio 接入',
    description:
      '通过 OAuth 2.1 PKCE 将 Claude Code、Cursor、Codex 与 WorkBuddy 直连至 https://omnimux.ai/api/mcp（7 组 Toolset / 14 项工具），或运行本地 omnimux mcp serve。',
    badge: 'MCP Streamable HTTP / OAuth 2.1 PKCE',
    h1: '通过 OmniMux MCP，让 AI 客户端零配置直连创作者与创作工作流',
    subtitle:
      '原生 Streamable HTTP 提供 OAuth 2.1 限额控制与 14 项工具，同时保留本地 @omnimux/cli Stdio 桥接，默认提供 18 项高内聚领域工具与技能资源。',
    compatLead:
      '支持 Claude Code、Codex、Cursor、WorkBuddy 与 OpenClaw 通过远程 HTTP OAuth 2.1 或本地 Stdio MCP 接入。',
    steps: MCP_STEPS,
    hubTitle: 'OmniMux MCP',
    hubSub: 'HTTP OAuth 2.1 / 本地 Stdio',
    flowCaps: [
      {
        title: 'OAuth 2.1 精细授权与限额',
        body: '单次与日额度保护、绑定 API Key，随时在 /security 撤销',
      },
      {
        title: '按需裁剪工具范围',
        body: '远程 HTTP 用 ?toolsets= 拆分，本地 Stdio 用 --toolsets、--read-only 或 --surface 过滤',
      },
      {
        title: '云端与本地双轨互补',
        body: '远程 /api/mcp 提供 14 项 OAuth 工具，本地 mcp serve 默认暴露 18 项领域工具与技能',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'MCP 调用演示',
    tryHeading: '受限额保护的强类型工具实战路径',
    tryBody:
      '切换场景预览 Agent 调用底层研究、数字人创作与 TikTok 草稿投递的真实参数约束。',
    tryCases: TRY_CASES_CLI,
    faq: FAQ,
  },
  cli: {
    ...SHELL,
    trackBridge: {
      label: '三轨分工入口',
      links: [
        {
          kind: 'mcp' as const,
          title: 'MCP 直连协议 (14 / 18 工具)',
          summary:
            '让 Claude Code、Codex、WorkBuddy 免脚本直调云端或本地工具。',
        },
        {
          kind: 'skills' as const,
          title: 'Agent 技能包 (20 Skills)',
          summary: '同步 9 Core + 11 Library 工作流规范到宿主目录。',
        },
      ],
    },
    path: AGENT_PATHS['zh-CN'].cli,
    title: 'OmniMux CLI | Agent 调研、创作与 TikTok 投递',
    description:
      '安装 @omnimux/cli，通过多宿主 Skills、omnimux doctor 与本地 Stdio MCP 在 Agent 中调用 8 平台视频抽取、数字人超分与 TikTok 直连草稿。',
    badge: 'Agent-First CLI v0.9 / agents.md',
    h1: '一个终端入口，把全栈调研与创作能力接入你的 Agent',
    subtitle:
      '支持 Claude Code、Codex、Cursor 与 WorkBuddy；自带分流设备登录、omnimux doctor 自检与 20 项分层官方 Skills。',
    steps: CLI_STEPS,
    hubTitle: 'omnimux',
    hubSub: 'npm 安装 / doctor 体检',
    flowCaps: [
      {
        title: '看爆款与抽视频',
        body: '7 平台创作者数据与 8 平台可播放 MP4 抽取',
      },
      {
        title: '数字人与超分创作',
        body: '角色换装 styling、视频检查与高清超分',
      },
      {
        title: '直连投递与灵感库',
        body: 'tiktok_direct 席位草稿与 Inspiration 分享',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: '命令实战演示',
    tryHeading: '每条指令都对应可运行的真实路由',
    tryBody:
      '切换左侧场景，查看在 Agent 终端中实际执行的 CLI 命令与防重参数规范（--request-id 至少 8 位字符）。',
    tryCases: TRY_CASES_CLI,
    faq: FAQ,
  },
  skills: {
    ...SHELL,
    trackBridge: {
      label: '三轨分工入口',
      links: [
        {
          kind: 'mcp' as const,
          title: 'MCP 直连协议 (14 / 18 工具)',
          summary:
            '用云端 Streamable HTTP OAuth 2.1 或本地 Stdio 18 工具执行调用。',
        },
        {
          kind: 'cli' as const,
          title: '命令行与环境变量 (CLI)',
          summary:
            '安装 @omnimux/cli，运行 omnimux doctor 诊断环境与流水线脚本。',
        },
      ],
    },
    path: AGENT_PATHS['zh-CN'].skills,
    title: 'OmniMux Skills | 多宿主 Core 与扩展技能包',
    description:
      '通过 npm install -g @omnimux/cli 同步 9 项 Core 与 11 项 Library 技能包到 Claude Code、Codex 与 WorkBuddy，内置 doctor 诊断。',
    badge: '20 Flat Skills / Multi-Host Sync',
    h1: '一套扁平官方 Skills，直接装进你的本地 Agent',
    subtitle:
      '默认按宿主安装 9 项 Core 技能避免上下文臃肿，并随附 omnimux doctor 悬空软链检测与本地 Stdio MCP 支持。',
    steps: [SKILL_STEP, CLI_STEPS[1], CLI_STEPS[2]],
    hubTitle: 'OmniMux Skills',
    hubSub: '9 Core 默认 / 11 扩展',
    flowCaps: [
      {
        title: '按宿主精准安装',
        body: '支持 --target claude/codex/workbuddy 与 --dir',
      },
      {
        title: 'Core 9 + 扩展 11',
        body: '覆盖调研、数字人、复刻与图文，支持 --only 按需装',
      },
      {
        title: 'agents.md 一键引导',
        body: '把标准指南发给 Agent 即可自动配置并自检',
      },
    ],
    cards: [...CORE_CARDS, ...SKILL_EXTRA_CARDS],
    tryTitle: '技能调用演示',
    tryHeading: '贴上链接或需求，Agent 自动命中对应 Skill',
    tryBody:
      '切换场景预览 Agent 实际调用的 CLI 动作；所有写操作默认支持 --dry-run 预览确认。',
    tryCases: TRY_CASES_SKILLS,
    faq: FAQ,
  },
}
