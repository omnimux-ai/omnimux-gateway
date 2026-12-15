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
// fork: 繁體中文 Agent 入口頁文案，用詞沿用落地頁既有譯法（影片／圖片／下載）。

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
    title: '安裝 CLI',
    command: 'npm install -g @omnimux/cli',
    body: '建議使用 npm 安裝（內附全套 Skills）；純指令列不需 Skills 時可用 curl -fsSL https://omnimux.ai/install.sh | bash。',
  },
  {
    title: '分流登入授權',
    command:
      'omnimux login --no-wait\n# 瀏覽器授權後執行：\nomnimux login --resume <flow_id>',
    body: '完成裝置碼授權後會儲存帳戶 PAT 權杖；也可前往控制台產生或管理權杖。',
    action: { label: '管理控制台金鑰', href: '/keys' },
  },
  {
    title: '環境健檢與可選 MCP',
    command: 'omnimux doctor\nomnimux setup --host claude --dry-run',
    body: '檢查安裝管道、憑證格式、Skill 同步與閘道連線，並按需啟用本機 Stdio MCP。',
  },
]

const SKILL_STEP: AgentStep = {
  title: '安裝 Core Skills',
  command:
    'npm install -g @omnimux/cli && omnimux skill install --user --target claude',
  body: '預設將 9 項 Core 技能安裝至宿主目錄；若需全部 20 項技能可加上 --profile all。',
}

const CORE_CARDS: AgentCard[] = [
  {
    title: '8 平台調研與影片抽取',
    body: '檢索 7 平台創作者與 Hook 數據，並抽取 8 平台可播放 MP4 影片檔。',
    mock: {
      type: 'checklist',
      rows: [
        { label: '支援檢索平台', value: 'yt tt rd x xhs dy ig' },
        { label: '影片抽取', value: '8 平台可播放 MP4' },
        { label: 'Hook 時間軸', value: '0:02 / 0:11 / 0:24' },
        { label: '輸出校驗', value: 'H.264 Ready', accent: true },
      ],
    },
  },
  {
    title: '生成短影音',
    body: '依據腳本或參考分鏡，統一呼叫閘道模型生成符合規格的短影音。',
    mock: {
      type: 'prompt',
      text: 'Generate a 30s TikTok product video from storyboard…',
      icon: 'video',
    },
  },
  {
    title: '生成 AI 圖片',
    body: '批量生成電商主圖、資訊圖與社群素材，支援至少 8 字元防重請求識別。',
    mock: {
      type: 'prompt',
      text: 'Studio skincare serum product shot, clean light…',
      icon: 'img',
    },
  },
  {
    title: 'AI 數位人工作室',
    body: '完成角色設計、換裝造型 styling、口播影片生成與 video inspect 檢測。',
    mock: { type: 'voice' },
  },
  {
    title: '影片畫質超分',
    body: '對既有素材執行清晰度檢查與高畫質超解析放大，輸出可發布畫面。',
    mock: { type: 'chips', chips: ['video inspect', 'styling', '高畫質超分'] },
  },
  {
    title: 'TikTok 直連投遞與靈感庫',
    body: '透過官方 tiktok_direct 檢查綁定席位、投遞收件匣草稿，並檢索靈感庫。',
    mock: {
      type: 'publish',
      rows: [
        {
          title: 'tiktok_direct 席位預檢',
          meta: '@studio_showcase / seats_vacant: 1',
          status: 'Ready',
        },
        {
          title: 'Inspiration 分享發布',
          meta: 'omnimux.ai/s/insp_demo01',
          status: 'Published',
        },
      ],
      chips: ['tiktok_direct 草稿', '席位查詢', 'Inspiration 庫'],
    },
  },
]

const SKILL_EXTRA_CARDS: AgentCard[] = [
  {
    title: '參考影片複刻工作流',
    body: '先拆解爆款參考片的 Hook 與分鏡節奏，再結合商品圖生成複刻影片。',
    mock: {
      type: 'chips',
      chips: ['recreate analyze', '結構拆解', '參數預覽'],
    },
  },
  {
    title: 'TikTok 帶貨圖文生成器',
    body: '規劃圖文輪播封面、分頁賣點與圖片素材，配合 tiktok_direct 上傳草稿。',
    mock: { type: 'chips', chips: ['封面', '分頁文案', '圖文草稿'] },
  },
]

const DOCTOR_CHECKS: AgentDoctorCheckRow[] = [
  {
    id: 'cli',
    status: 'pass',
    detail: '偵測 npm 全域、原始碼或二進位管道與 Node 執行環境',
  },
  {
    id: 'auth',
    status: 'pass',
    detail: '檢查帳戶 PAT 格式，攔截誤填的 sk- 模型金鑰',
  },
  {
    id: 'skills',
    status: 'warn',
    detail: '掃描多宿主目錄偏移與懸空軟連結 dangling_link',
  },
  {
    id: 'gateway',
    status: 'pass',
    detail: '探測 /api/status 與 /api/user/self（支援 --offline）',
  },
]

const SKILL_SUMMARIES: Record<AgentSkillId, string> = {
  omnimux: '總控路由與帳號驗證中心（login / tokens / doctor / setup / mcp）',
  'omnimux-research': '7 平台創作者數據檢索與 8 平台可播放 MP4 影片抽取',
  'omnimux-influencer': '數位人建角、styling 換裝、video inspect 與高畫質超分',
  'omnimux-social':
    '官方 tiktok_direct 席位、收件匣草稿與 Inspiration 靈感發布',
  'recreate-viral-video': '拆解爆款參考影片分鏡並生成商品複刻成片',
  'video-analysis': '提取字幕轉錄、評論痛點與開場 3 秒 Hook 結構',
  'video-creation': '檢索可用影片模型並提交生成任務與非同步輪詢',
  'image-creation': '檢索生圖模型並生成主圖、海報與賣點素材',
  'slideshow-creation': '製作 TikTok 圖文輪播封面、文案與圖文草稿',
  'video-script-creation': '撰寫高轉化短影音口播腳本與多版本開場',
  'video-prompt-generation': '對照模型能力契約撰寫標準化影片生成提示詞',
  'ugc-commerce-video-skill': '結合數位人角色製作一致風格的 UGC 實測短片',
  'video-storyboard': '拆解多鏡頭畫面構成與分鏡切換腳本',
  'video-storyboard-planning': '規劃多鏡頭商業短片節奏與鏡頭清單',
  'social-card': '設計高可讀性的社群圖文知識卡片內容',
  'image-recreation': '上傳本機商品參考圖並進行靜物場景複刻',
  'product-image-set': '規劃並生成單品多場景電商套圖',
  'multi-angle-product-image': '生成一致光影下的多機位商品細節展示圖',
  'a-plus-content': '規劃跨境商品詳情頁 A+ 結構與視覺配圖',
  infographic: '製作清晰對比參數的產品資訊圖',
}

const TRY_CASES: AgentTryCase[] = [
  {
    label: '8 平台影片與 Hook 拆解',
    prompt: `用 omnimux research 提取 Hook 並下載可播放 MP4：${EXAMPLE_TIKTOK_URL}`,
    trace: `$ omnimux research transcript "${EXAMPLE_TIKTOK_URL}"\n$ omnimux research video \\\n  "${EXAMPLE_TIKTOK_URL}" --output ./ref.mp4\n-> Hook: 痛點對比 (00:00 - 00:03)\n-> Video: 已儲存 ./ref.mp4 (H.264 可播放 MP4)`,
  },
  {
    label: '數位人造型與高畫質超分',
    prompt: '先健檢參考片段清晰度，再送出人物換裝造型與超分任務',
    trace:
      '$ omnimux influencer video inspect --video ./clip.mp4 --mode motion\n$ omnimux influencer styling create --subject ./portrait.png --template costume=costume-smart-trench:default --dry-run\n$ omnimux influencer upscale create --media-type video --source-task tsk_102 --request-id upscale-001 --yes\n-> request-id=upscale-001 (通過 >=8 字元防重校驗)',
  },
  {
    label: 'TikTok 直連席位與草稿投遞',
    prompt: '查詢可用綁定席位，並將成片投遞至官方收件匣草稿',
    trace:
      '$ omnimux social seats\n-> seats_purchased: 2, seats_occupied: 1, seats_vacant: 1\n$ omnimux social post --provider tiktok_direct --accounts 12 --file ./final.mp4 --is-aigc=true --idempotency-key tt-draft-001\n-> 已投遞至 TikTok 官方創作者收件匣草稿',
  },
  {
    label: 'Inspiration 靈感檢索與分享',
    prompt: '檢索近期熱門靈感範本，並將本次成片發布成分享連結',
    trace:
      '$ omnimux inspiration public --type video --sort hot --page-size 5\n$ omnimux inspiration publish --category product-ads --title "Studio bottle" --prompt ./prompt.txt --media ./final.mp4 --expire 3days\n-> share_url: https://omnimux.ai/s/insp_demo01',
  },
]

const FAQ: { q: string; a: string }[] = [
  {
    q: '為什麼安裝 Skills 建議使用 npm 安裝 @omnimux/cli？',
    a: '透過 npm install -g @omnimux/cli 會完整附帶 20 項扁平化 Skill 目錄（Core 9 項 + Library 11 項）；單檔二進位腳本 install.sh 不包含本機 skill/ 目錄。',
  },
  {
    q: 'OMNIMUX_ACCESS_TOKEN 與模型 API Key（sk-）有何差異？',
    a: 'OMNIMUX_ACCESS_TOKEN 應填入帳戶個人存取權杖 pat_...（建議由 omnimux login --no-wait 取得）；呼叫模型所需的 sk-... 金鑰由 omnimux tokens 於記憶體中按需解析。',
  },
  {
    q: '預設會安裝幾個 Skills？如何依需求擴展？',
    a: '執行 omnimux skill install --user --target <host> 預設僅安裝 9 項 Core 核心技能以維持精簡上下文；需要全部 20 項可加上 --profile all 或 --only <id>。',
  },
  {
    q: '什麼是 https://omnimux.ai/agents.md？',
    a: '這是專為 AI Agent 提供的標準接入指南。直接將該網址貼給 Claude Code、Codex 或 Cursor，Agent 即可依步驟安裝 CLI、同步 Skills 並執行 doctor 自檢。',
  },
  {
    q: '是否支援遠端託管 MCP？',
    a: '目前提供零依賴的本機 Stdio MCP（omnimux mcp serve）與 omnimux setup 設定合併工具，不提供遠端託管 HTTP MCP 端點。',
  },
  {
    q: '需要額外收費嗎？',
    a: '沒有訂閱制費用，CLI、Skills 與本機 Stdio MCP 不另加價，用量與控制台餘額一致（體驗包為付費方案，按次依實際消耗扣點）。',
  },
  {
    q: '目前支援哪些平台調研、影片增強與發布流程？',
    a: '支援 7 平台創作者與 Hook 數據檢索及 8 平台可播放 MP4 抽取；影片增強聚焦高畫質超解析與清晰度檢查；TikTok 流程走官方 tiktok_direct 席位與收件匣草稿投遞。',
  },
  {
    q: '安裝或同步發生問題該怎麼辦？',
    a: '執行 omnimux doctor 檢查安裝管道、權杖格式、懸空軟連結與閘道連線；發現技能漂移可執行 omnimux skill update --user 修復。',
  },
]

const SHELL = {
  stepLabel: '設定步驟',
  hostAria: '選擇目標 Agent 宿主',
  hostCustomLabel: '自訂目錄',
  hostPathLabel: '目前宿主技能目錄與目標參數',
  hostMcpLabel: '本機 MCP 與 Setup 支援',
  hostMcpNotes: {
    claude: '支援 omnimux setup --host claude 與本機 Stdio MCP',
    codex: '支援 omnimux setup --host codex 與本機 Stdio MCP',
    cursor: '自動安全合併 Cursor mcp.json，保留既有項目',
    workbuddy: '支援 --target workbuddy 同步與 WORKBUDDY mcp.json',
    openclaw: '支援 --target auto 自動偵測多宿主目錄',
    custom: '透過 --dir <path> 同步至任意專案或自訂目錄',
  },
  agentPromptTitle: '方式一：讓 Agent 直接讀取 agents.md 完成設定',
  agentPromptTag: 'GET /agents.md',
  agentPromptTemplate:
    '請閱讀 https://omnimux.ai/agents.md ，透過 npm 安裝 @omnimux/cli，為 {host} 同步 Core Skills（{targetArg}），並執行 omnimux doctor 確認環境就緒。',
  binaryNote:
    '說明：單檔二進位腳本 install.sh 僅含 CLI 執行檔，不包含 skill/ 資源目錄。',
  tokenNote:
    '注意：請勿將 sk- 模型金鑰填入 OMNIMUX_ACCESS_TOKEN；帳戶權杖請透過 omnimux login 取得並以 doctor 驗證。',
  compatTitle: '相容所有主流本機 Agent',
  compatLead:
    '支援 Claude Code、Codex、Cursor、WorkBuddy 與 OpenClaw，統一採用扁平技能目錄與本機 Stdio MCP。',
  flowLabels: {
    agents: '你的本機 AI Agent',
    hub: 'OmniMux CLI / Skills',
    caps: '真實閘道與工具能力',
  },
  diagTitle: '環境健檢與本機 Stdio MCP',
  diagLead:
    '先以 omnimux doctor 確認憑證與軟連結狀態，再依需求使用 omnimux setup 或 mcp serve 接上工具。',
  doctorTitle: 'omnimux doctor 檢查項目',
  doctorCols: { check: '檢查項', status: '狀態', detail: '核查內容' },
  doctorChecks: DOCTOR_CHECKS,
  mcpTitle: '本機 Stdio MCP 設定',
  mcpLead: '依目前選擇的宿主產生預覽或安全設定指令：',
  mcpNote:
    'omnimux mcp tools --read-only 會自動排除金鑰操作與遞迴安裝指令，僅暴露業務工具與只讀資源。',
  catalogTitle: '20 項扁平技能目錄（Core 9 / Library 11）',
  catalogLead:
    '預設僅安裝 9 項高頻 Core 技能以精簡上下文，其餘 11 項垂類創作技能可用 --only 按需擴充。',
  catalogTabs: {
    core: 'Core 預設包含 (9)',
    library: 'Library 按需擴充 (11)',
    all: '全部技能 (20)',
  },
  catalogTierChips: { core: '核心', library: '擴充' },
  catalogDetailLabels: {
    install: '目前宿主安裝指令',
    cli: '對應 CLI 指令',
    tierCore: 'CORE 預設包含',
    tierLibrary: 'LIBRARY 按需擴充',
  },
  skillSummaries: SKILL_SUMMARIES,
  coreTitle: '核心能力邊界',
  coreLead:
    '僅呈現目前線上穩定可用且於 CLI 具備真實契約的調研、創作、超分與社群投遞能力。',
  copy: '複製',
  copied: '已複製',
  kindAria: 'Agent 入口切換',
  kindCli: 'CLI',
  kindSkills: 'Skills',
  ctaTitle: '準備好串接工作流了嗎',
  ctaBody: '直接檢視標準 agents.md 指南，或在控制台管理帳戶存取權杖。',
  ctaButton: '管理控制台金鑰',
  agentsGuideLabel: '檢視 agents.md',
  faqTitle: '常見問題',
}

export const zhTW: Record<'cli' | 'skills', AgentPageContent> = {
  cli: {
    ...SHELL,
    path: AGENT_PATHS['zh-TW'].cli,
    title: 'OmniMux CLI | Agent 調研、創作與 TikTok 投遞',
    description:
      '安裝 @omnimux/cli，透過多宿主 Skills、omnimux doctor 與本機 Stdio MCP 呼叫 8 平台抽片、數位人超分與 TikTok 直連草稿。',
    badge: 'Agent-First CLI v0.7 / agents.md',
    h1: '一個終端入口，將全棧調研與創作能力接入你的 Agent',
    subtitle:
      '支援 Claude Code、Codex、Cursor 與 WorkBuddy；內建分流裝置登入、omnimux doctor 自檢與 20 項分層官方 Skills。',
    steps: CLI_STEPS,
    hubTitle: 'omnimux',
    hubSub: 'npm 安裝 / doctor 體檢',
    flowCaps: [
      {
        title: '看爆款與抽影片',
        body: '7 平台創作者數據與 8 平台可播放 MP4 抽取',
      },
      {
        title: '數位人與超分創作',
        body: '角色換裝 styling、影片檢查與高畫質超分',
      },
      {
        title: '直連投遞與靈感庫',
        body: 'tiktok_direct 席位草稿與 Inspiration 分享',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: '指令實戰演示',
    tryHeading: '每條指令皆對應可運行的真實路由',
    tryBody:
      '切換左側場景，檢視在 Agent 終端中實際執行的 CLI 指令與防重參數規範（--request-id 至少 8 字元）。',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  skills: {
    ...SHELL,
    path: AGENT_PATHS['zh-TW'].skills,
    title: 'OmniMux Skills | 多宿主 Core 與擴充技能包',
    description:
      '透過 npm install -g @omnimux/cli 同步 9 項 Core 與 11 項 Library 技能包至 Claude Code、Codex 與 WorkBuddy，內建 doctor 診斷。',
    badge: '20 Flat Skills / Multi-Host Sync',
    h1: '一套扁平官方 Skills，直接裝進你的本機 Agent',
    subtitle:
      '預設依宿主安裝 9 項 Core 技能避免上下文臃腫，並附帶 omnimux doctor 懸空軟連結檢測與本機 Stdio MCP 支援。',
    steps: [SKILL_STEP, CLI_STEPS[1], CLI_STEPS[2]],
    hubTitle: 'OmniMux Skills',
    hubSub: '9 Core 預設 / 11 擴充',
    flowCaps: [
      {
        title: '依宿主精準安裝',
        body: '支援 --target claude/codex/workbuddy 與 --dir',
      },
      {
        title: 'Core 9 + 擴充 11',
        body: '涵蓋調研、數位人、複刻與圖文，支援 --only 按需裝',
      },
      {
        title: 'agents.md 一鍵引導',
        body: '將標準指南交給 Agent 即可自動設定並自檢',
      },
    ],
    cards: [...CORE_CARDS, ...SKILL_EXTRA_CARDS],
    tryTitle: '技能呼叫演示',
    tryHeading: '貼上連結或需求，Agent 自動命中對應 Skill',
    tryBody:
      '切換場景預覽 Agent 實際呼叫的 CLI 動作；寫入類操作預設支援 --dry-run 預覽確認。',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
}
