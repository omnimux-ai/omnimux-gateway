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
// fork: 日本語 Agent 入口ページのコピー。用語は既存のランディングページに合わせる
// （動画／画像／ダウンロード）。コマンドは cli/README.md に実在するもののみ。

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
    title: 'CLI をインストール',
    command: 'npm install -g @omnimux/cli',
    body: 'Skills 一式を含めるため npm での導入を推奨します。CLI 単体のみ必要な場合は curl -fsSL https://omnimux.ai/install.sh | bash も利用できます。',
  },
  {
    title: 'デバイスコードでログイン',
    command:
      'omnimux login --no-wait\n# ブラウザ承認後に実行:\nomnimux login --resume <flow_id>',
    body: '認可完了後にアカウント PAT (pat_...) が保存されます。コンソールのキー管理画面も利用できます。',
    action: { label: 'コンソールキー管理', href: '/keys' },
  },
  {
    title: 'doctor 診断と MCP 設定',
    command: 'omnimux doctor\nomnimux setup --host claude --dry-run',
    body: '導入経路、PAT 形式、Skill リンクとゲートウェイ疎通を確認し、必要に応じローカル Stdio MCP を設定します。',
  },
]

const SKILL_STEP: AgentStep = {
  title: 'Core Skills を導入',
  command:
    'npm install -g @omnimux/cli && omnimux skill install --user --target claude',
  body: '既定で主要 9 件の Core スキルを選択先ホストへ導入します。全 20 件導入時は --profile all を指定してください。',
}

const CORE_CARDS: AgentCard[] = [
  {
    title: '8 媒体リサーチと MP4 抽出',
    body: '7 プラットフォームの指標取得と 8 プラットフォームからの再生可能 MP4 抽出に対応します。',
    mock: {
      type: 'checklist',
      rows: [
        { label: '指標取得', value: 'yt tt rd x xhs dy ig' },
        { label: '動画抽出', value: '8 媒体 MP4 抽出' },
        { label: 'タイムライン', value: '0:02 / 0:11 / 0:24' },
        { label: '出力形式', value: 'H.264 Ready', accent: true },
      ],
    },
  },
  {
    title: 'ショート動画を生成',
    body: '台本や絵コンテから仕様チェック済みの商品紹介ショート動画を生成します。',
    mock: {
      type: 'prompt',
      text: 'Generate a 30s TikTok product video from storyboard…',
      icon: 'video',
    },
  },
  {
    title: 'AI 画像を生成',
    body: 'EC メイン画像やSNSバナーを 8 文字以上の冪等 request-id 付きで生成します。',
    mock: {
      type: 'prompt',
      text: 'Studio skincare serum product shot, clean light…',
      icon: 'img',
    },
  },
  {
    title: 'AI インフルエンサー',
    body: 'キャラクター設計、衣装 styling、口パク動画生成と video inspect を実行します。',
    mock: { type: 'voice' },
  },
  {
    title: '高画質化と動画検査',
    body: '既存動画の画質検査と HD 超解像アップスケールで公開品質に整えます。',
    mock: { type: 'chips', chips: ['video inspect', 'styling', 'HD 超解像'] },
  },
  {
    title: 'TikTok 直連と Inspiration',
    body: '公式 tiktok_direct の席枠確認と受信トレイ下書き送信、Inspiration 検索や共有に対応。',
    mock: {
      type: 'publish',
      rows: [
        {
          title: 'tiktok_direct 席枠確認',
          meta: '@studio_showcase / seats_vacant: 1',
          status: 'Ready',
        },
        {
          title: 'Inspiration 共有リンク',
          meta: 'omnimux.ai/s/insp_demo01',
          status: 'Published',
        },
      ],
      chips: ['tiktok_direct 下書き', '席枠照会', 'Inspiration 検索'],
    },
  },
]

const SKILL_EXTRA_CARDS: AgentCard[] = [
  {
    title: '参考動画の再現フロー',
    body: '参考動画の Hook とテンポを解析し、自社商品に合わせた再現動画を構成します。',
    mock: {
      type: 'chips',
      chips: ['recreate analyze', '構成分解', 'Dry-run 確認'],
    },
  },
  {
    title: 'TikTok カルーセル制作',
    body: '商品写真からカバーと各スライド文案を設計し、tiktok_direct 下書きへ送ります。',
    mock: { type: 'chips', chips: ['カバー', 'スライド文案', '写真下書き'] },
  },
]

const DOCTOR_CHECKS: AgentDoctorCheckRow[] = [
  {
    id: 'cli',
    status: 'pass',
    detail: 'npm グローバル／ソース／バイナリ経路と Node 環境を確認',
  },
  {
    id: 'auth',
    status: 'pass',
    detail: 'PAT 形式を検証し、誤入力された sk- キーを検知',
  },
  {
    id: 'skills',
    status: 'warn',
    detail: '複数ホストのズレやリンク切れ dangling_link を検知',
  },
  {
    id: 'gateway',
    status: 'pass',
    detail: '/api/status と /api/user/self を疎通確認（--offline 対応）',
  },
]

const SKILL_SUMMARIES: Record<AgentSkillId, string> = {
  omnimux: '統合ルーター、認証、トークン、doctor、setup、Stdio MCP',
  'omnimux-research': '7 媒体クリエイター指標照会と 8 媒体再生可能 MP4 抽出',
  'omnimux-influencer':
    'キャラクター設計、styling、動画、HD 超解像、video inspect',
  'omnimux-social':
    '公式 tiktok_direct 席枠、受信トレイ下書きと Inspiration 共有',
  'recreate-viral-video': 'ヒット動画の構成解析と商品向け動画の再生成',
  'video-analysis': '文字起こし、コメント分析、冒頭 3 秒 Hook の抽出',
  'video-creation': '動画モデル検索、生成ジョブ送信、非同期ポーリング',
  'image-creation': '画像モデル検索と商品ビジュアルやポスター生成',
  'slideshow-creation': 'TikTok カルーセル構成と写真下書き投稿',
  'video-script-creation': '訴求軸の明確なショート動画ナレーション台本作成',
  'video-prompt-generation': 'モデル仕様に沿った動画生成プロンプト整形',
  'ugc-commerce-video-skill': 'デジタル人物を使った統一感ある UGC レビュー制作',
  'video-storyboard': '複数カットの構図とシーン切り替え設計',
  'video-storyboard-planning': '商業ショート動画のカット割りと進行表設計',
  'social-card': '視認性を重視した SNS 向け図解カードの生成',
  'image-recreation': '商品参照画像をアップロードしてスタジオ構図を再現',
  'product-image-set': '単一商品の複数シーン撮影セットを一括設計',
  'multi-angle-product-image': '統一ライティングでの多角度ディテール画像生成',
  'a-plus-content': '越境 EC 商品詳細ページ向け A+ モジュール企画',
  infographic: '比較表と特徴訴求の高解像度インフォグラフィック作成',
}

const TRY_CASES: AgentTryCase[] = [
  {
    label: '8 媒体 MP4 抽出と Hook 分解',
    prompt: `omnimux research で Hook 文字起こしと再生可能 MP4 を保存：${EXAMPLE_TIKTOK_URL}`,
    trace: `$ omnimux research transcript "${EXAMPLE_TIKTOK_URL}"\n$ omnimux research video \\\n  "${EXAMPLE_TIKTOK_URL}" --output ./ref.mp4\n-> Hook: 課題提示型 (00:00 - 00:03)\n-> Video: 保存完了 ./ref.mp4 (H.264 MP4)`,
  },
  {
    label: '衣装変更、動画検査と HD 超解像',
    prompt: '手元動画の解像度を確認し、衣装 styling 確認後に HD 超解像を実行',
    trace:
      '$ omnimux influencer video inspect --video ./clip.mp4 --mode motion\n$ omnimux influencer styling create --subject ./portrait.png --template costume=costume-smart-trench:default --dry-run\n$ omnimux influencer upscale create --media-type video --source-task tsk_102 --request-id upscale-001 --yes\n-> request-id=upscale-001 (8 文字以上チェック通過)',
  },
  {
    label: 'TikTok 直連の席枠照会と下書き送信',
    prompt: '契約席枠の空きを確認し、final.mp4 を公式下書きへ送信',
    trace:
      '$ omnimux social seats\n-> seats_purchased: 2, seats_occupied: 1, seats_vacant: 1\n$ omnimux social post --provider tiktok_direct --accounts 12 --file ./final.mp4 --is-aigc=true --idempotency-key tt-draft-001\n-> TikTok 公式クリエイター受信トレイへ送信完了',
  },
  {
    label: 'Inspiration 検索と共有リンク作成',
    prompt: '公開中の人気動画テンプレートを検索し、成果物を共有 URL 化',
    trace:
      '$ omnimux inspiration public --type video --sort hot --page-size 5\n$ omnimux inspiration publish --category product-ads --title "Studio bottle" --prompt ./prompt.txt --media ./final.mp4 --expire 3days\n-> share_url: https://omnimux.ai/s/insp_demo01',
  },
]

const FAQ: { q: string; a: string }[] = [
  {
    q: 'Skills を使う場合に npm インストールが推奨される理由は？',
    a: 'npm install -g @omnimux/cli には 20 件のフラットな skill/ ディレクトリ一式が同梱されます。install.sh の単体バイナリには skill/ が含まれません。',
  },
  {
    q: 'OMNIMUX_ACCESS_TOKEN と sk- API キーの違いは？',
    a: 'OMNIMUX_ACCESS_TOKEN にはアカウント用 PAT (pat_...) を設定します（omnimux login --no-wait で取得可）。モデル呼び出し用 sk- キーは omnimux tokens がメモリ上で解決します。',
  },
  {
    q: '初期導入で何件の Skills が入りますか？',
    a: 'omnimux skill install --user --target <host> はコンテキスト節約のため既定で 9 件の Core のみ導入します。全 20 件は --profile all、個別追加は --only <id> を使います。',
  },
  {
    q: 'https://omnimux.ai/agents.md とは何ですか？',
    a: 'AI Agent 向けの自動セットアップ仕様書です。URL を Claude Code や Codex に渡すだけで CLI 導入、Skill 同期、doctor 検査まで案内できます。',
  },
  {
    q: 'リモートホスト型 HTTP MCP はありますか？',
    a: '両対応です。OAuth 2.1 PKCE と ?toolsets= 分割・利用上限付きの https://omnimux.ai/api/mcp に直接接続でき、ローカル環境向けには omnimux mcp serve も利用できます。',
  },
  {
    q: '追加料金はかかりますか？',
    a: 'サブスクリプション契約は不要で、CLI や Skills 自体の追加料金はありません。体験パックは有料で、利用時はサイトと同じ残高から都度消費されます。',
  },
  {
    q: 'どのプラットフォームと投稿フローに対応していますか？',
    a: '7 媒体の指標照会と 8 媒体からの再生可能 MP4 抽出、video inspect と HD 超解像による高画質化、公式 tiktok_direct の席枠照会および受信トレイ下書き送信に対応しています。',
  },
  {
    q: '導入後に動かない場合の切り分け方法は？',
    a: 'omnimux doctor で導入経路、トークン形式、リンク切れ、API 疎通を一括点検し、Skill の再同期は omnimux skill update --user を実行してください。',
  },
]

const SHELL = {
  stepLabel: 'セットアップ',
  hostAria: '対象 Agent ホストを選択',
  hostCustomLabel: 'カスタム --dir',
  hostPathLabel: '導入先スキルディレクトリとフラグ',
  hostMcpLabel: '対応ホストと接続方式',
  hostMcpNotes: {
    claude:
      '既定はネイティブ HTTP OAuth 2.1（14 ツール）、ローカル Stdio 18 ツールにも対応',
    codex:
      '既定はネイティブ codex mcp add（14 ツール）、ローカル Stdio 18 ツールにも対応',
    cursor:
      'mcp.json にリモート Streamable HTTP を設定、または setup で安全に統合可能',
    workbuddy:
      'omnimux setup --host workbuddy でローカル 18 ツール（80 上限未満）と Skills を同期',
    openclaw:
      '@omnimux/cli と --target auto で Skills 同期やスクリプト連携に最適',
    custom:
      '任意の環境から https://omnimux.ai/api/mcp または omnimux mcp serve で接続可能',
  },
  agentPromptTitle: 'Agent に agents.md を読ませて接続方式を自動選択する',
  agentPromptTag: 'GET /agents.md',
  agentPromptTemplate:
    'https://omnimux.ai/agents.md を読み、{host} に最適な方式（ネイティブクライアントはリモート HTTP OAuth 2.1、デスクトップは @omnimux/cli ローカル Stdio 18 ツール、ターミナルは CLI + Skills {targetArg}）で構成し検証してください。',
  binaryNote:
    '注記：install.sh の単体バイナリには skill/ が含まれません。Skills を入れる場合は npm を使用してください。',
  tokenNote:
    '注意：モデル用 sk- キーを OMNIMUX_ACCESS_TOKEN に入れないでください。omnimux login で PAT を設定し doctor で検証できます。',
  compatTitle: '主要ローカル Agent に幅広く対応',
  compatLead:
    'Claude Code、Codex、Cursor、WorkBuddy、OpenClaw 向けの統一ディレクトリ同期とローカル Stdio MCP。',
  flowLabels: {
    agents: 'ローカルの AI Agent',
    hub: 'OmniMux CLI / Skills',
    caps: '稼働中の実ゲートウェイ機能',
  },
  diagTitle: '環境診断とローカル Stdio MCP',
  diagLead:
    'omnimux doctor で認証とリンク切れを点検し、必要に応じて omnimux setup または mcp serve で接続します。',
  doctorTitle: 'omnimux doctor 点検項目',
  doctorCols: { check: '項目', status: '結果', detail: '検証内容' },
  doctorChecks: DOCTOR_CHECKS,
  mcpTitle: 'ローカル Stdio MCP 設定',
  mcpLead: '選択中ホスト向けのドライラン確認や設定コマンド：',
  mcpNote:
    'omnimux mcp tools --read-only は機密管理系や再帰コマンドを除外し、業務ツールと omnimux://skills/* を安全に公開します。',
  catalogTitle: '20 件の階層化スキル一覧（Core 9 / Library 11）',
  catalogLead:
    '標準では高頻度の Core 9 件のみを導入しコンテキスト肥大を防止します。残りは --only や --profile all で追加可能です。',
  catalogTabs: {
    core: 'Core 既定導入 (9)',
    library: 'Library 拡張 (11)',
    all: 'すべて表示 (20)',
  },
  catalogTierChips: { core: 'Core', library: 'Library' },
  catalogDetailLabels: {
    install: '選択ホスト用インストールコマンド',
    cli: '対応 CLI コマンド',
    tierCore: 'CORE 既定対象',
    tierLibrary: 'LIBRARY 個別追加',
  },
  skillSummaries: SKILL_SUMMARIES,
  coreTitle: '提供中の実機能一覧',
  coreLead:
    '稼働中 API と CLI コントラクトに裏付けられた 8 媒体動画抽出、AI インフルエンサー、超解像、TikTok 直連を掲載しています。',
  copy: 'コピー',
  copied: 'コピー済み',
  kindAria: 'Agent の入口',
  kindMcp: 'MCP',
  kindCli: 'CLI',
  kindSkills: 'Skills',
  mcpSection: {
    title: 'ホスト型 Streamable HTTP とローカル Stdio MCP',
    lead: 'インストール不要のクライアントは OAuth 2.1 PKCE でクラウドの 14 ツールへ直結し、ローカル環境は @omnimux/cli で標準 18 個のドメインツールとスキル資源に接続します。',
    remoteTab: 'リモート HTTP (OAuth 2.1)',
    stdioTab: 'ローカル Stdio ブリッジ',
    endpointLabel: 'MCP サーバーエンドポイント',
    configLabel: 'クライアント設定スニペット',
    stdioInspectLabel: 'ローカル Stdio の CLI ツール・スキルを確認',
    readOnlyFilter: '読み取り専用のみ',
    allToolsets: '全 Toolset (7)',
    toolCountLabel: '有効ツール数: {count}',
    readOnlyBadge: '読み取り専用',
    writeBadge: '書き込み / 従量課金',
    anyGrantScope: '任意の認証済み OAuth トークン',
    stdioToolsetNote:
      'ローカル Stdio（omnimux mcp serve）は既定で 18 個のドメイン集約ツール（omnimux_assets_catalog/list/resolve を維持）と omnimux://skills/* を提供し、--toolsets や --read-only（全リーフ出力は --surface full）に対応します。リモート HTTP は ?toolsets= で 14 OAuth ツールを分割します。',
    remoteReadOnlyNote:
      'リモート HTTP では /oauth/consent で選択する OAuth スコープによって読み取り専用制御を行います。',
    oauthHint:
      'リモート接続は /oauth/consent で OAuth 2.1 PKCE 認可を行い、1回上限と日次上限を設定し、セキュリティ画面から即時失効できます。',
    securityLinkLabel: '連携済みクライアントを管理',
    stdioAuthHint:
      'ローカル Stdio はブラウザ OAuth ではなく、omnimux login で取得したローカル PAT（OMNIMUX_ACCESS_TOKEN）で認証します。',
    keysLinkLabel: 'コンソールキー管理',
    toolsets: {
      account: {
        label: 'account',
        summary: 'アカウント情報、クレジット残高、利用ログを参照します。',
      },
      media: {
        label: 'media',
        summary:
          'モデル一覧確認、コスト見積もり、素材アップロード、タスク監視を行います。',
      },
      influencer: {
        label: 'influencer',
        summary:
          'デジタル人物アセット取得、生成実行、参考動画の解析を行います。',
      },
      inspiration: {
        label: 'inspiration',
        summary: '公開インスピレーション事例やプロンプト例を検索します。',
      },
      social: {
        label: 'social',
        summary: '連携済み TikTok アカウント状態の確認と下書き送信を行います。',
      },
      research: {
        label: 'research',
        summary:
          'SNS クリエイター指標、文字起こし、再生可能な MP4 を取得します。',
      },
      relay: {
        label: 'relay',
        summary:
          '設定された上限および API キー制約のもとでモデル中継を実行します。',
      },
    },
    tools: {
      omnimux_account_info:
        'アカウント基本情報、プラン、クレジット残高を取得します。',
      omnimux_usage_logs: '最近のリクエスト履歴と消費クレジットを取得します。',
      omnimux_models_list:
        '利用可能なテキスト・画像・音声・動画モデルを一覧表示します。',
      omnimux_estimate_cost: '生成実行前の概算クレジットを見積もります。',
      omnimux_file_upload:
        '素材ファイルをアップロードしてゲートウェイ参照を取得します。',
      omnimux_task_get: '非同期メディア生成タスクの状態と結果を取得します。',
      omnimux_influencer_assets:
        '保存済み AI インフルエンサー資産とスロットを参照します。',
      omnimux_influencer_create:
        'デジタル人物の画像・動画生成ジョブを開始します。',
      omnimux_influencer_analyze: '参照動画の構成と制作要素を解析します。',
      omnimux_inspiration: '公開インスピレーションテンプレートを検索します。',
      omnimux_social_accounts: '連携済み SNS 投稿席枠とクォータを参照します。',
      omnimux_social_post:
        '連携済み TikTok アカウントの受信トレイへ動画やカルーセルの下書きを送信します。',
      omnimux_research:
        '複数媒体の指標、字幕テキスト、再生可能な MP4 URL を取得します。',
      omnimux_relay_execute:
        '利用上限の範囲内でゲートウェイ経由のモデル推論を実行します。',
    },
    stdioAllToolsets: '標準 18 ツール (Curated)',
    stdioSurfaceFullToggle: '拡張サーフェスを含める (--surface full)',
    stdioFullSurfaceNote:
      '既定では 18 個の高凝集ドメインツールのみを公開し、WorkBuddy などの 80 ツール上限を回避します。全コマンドが必要な場合のみ --surface full を有効化するか、--toolsets で任意グループ（デフォルト群+hosted など）を指定してください。',
    stdioToolsets: {
      account: {
        label: 'アカウント・モデル',
        summary: '残高、利用ログ、利用可能モデル一覧を参照（読み取り専用）。',
      },
      media: {
        label: 'メディア・タスク',
        summary: 'ファイルアップロード、非同期ジョブ確認、Web 読込を実行。',
      },
      assets: {
        label: 'アセットライブラリ',
        summary:
          'クリエイター向け登録アセットを検索・一覧・解決（読み取り専用）。',
      },
      influencer: {
        label: 'AI インフルエンサー',
        summary: '保存済みキャラクター参照と生成・動画解析を実行。',
      },
      inspiration: {
        label: 'インスピレーション',
        summary: '公開テンプレートの閲覧や共有リンクの公開を実行。',
      },
      social: {
        label: 'TikTok 投稿',
        summary: 'tiktok_direct 席枠の確認と受信トレイへの下書き送信を実行。',
      },
      research: {
        label: 'クリエイター調査',
        summary: '7 媒体の指標分析、字幕取得、8 媒体の MP4 抽出を実行。',
      },
      relay: {
        label: 'モデルリレー',
        summary: 'トークン利用上限内でゲートウェイ経由の推論を実行。',
      },
      hosted: {
        label: '拡張ホスト機能 (任意)',
        summary:
          '--toolsets hosted 単独指定時はこの 2 ツールのみを公開します。既定群と併用する場合はカンマ区切りまたは --surface full を指定します。',
      },
    },
    stdioTools: {
      omnimux_account_info:
        'ログイン情報、プラン、残クレジットを取得（読み取り専用）。',
      omnimux_usage_logs:
        '直近のリクエスト履歴とクレジット消費を取得（読み取り専用）。',
      omnimux_models_list:
        '有効なテキスト・画像・音声・動画モデルを一覧（読み取り専用）。',
      omnimux_file_upload:
        'ローカル素材をアップロードしてゲートウェイ参照を取得。',
      omnimux_task_get:
        '非同期の生成・超解像ジョブの状態と結果を取得（読み取り専用）。',
      omnimux_web_read:
        'Web ページ本文と構造化テキストを抽出（読み取り専用）。',
      omnimux_assets_catalog:
        '登録済みアセットカタログの分類と件数を取得（読み取り専用）。',
      omnimux_assets_list:
        '条件に一致する再利用可能なアセット一覧を取得（読み取り専用）。',
      omnimux_assets_resolve:
        'アセット ID の詳細と利用可能な参照 URL を解決（読み取り専用）。',
      omnimux_influencer_assets:
        '保存済み AI インフルエンサー資産を参照（読み取り専用）。',
      omnimux_influencer_create:
        'デジタル人物の画像・着せ替え・口パク動画を生成。',
      omnimux_influencer_analyze: '参考動画のフック・構成・撮影要素を解析。',
      omnimux_inspiration_browse:
        '公開インスピレーションライブラリを閲覧（読み取り専用）。',
      omnimux_inspiration_publish:
        '制作結果を共有可能な Inspiration ページへ公開。',
      omnimux_social_accounts:
        '連携済み TikTok 投稿席枠とクォータを参照（読み取り専用）。',
      omnimux_social_post:
        '連携済み TikTok 受信トレイへ動画またはカルーセルを送信。',
      omnimux_research:
        '複数媒体の指標、文字起こし、再生可能な MP4 を抽出（読み取り専用）。',
      omnimux_relay_execute:
        '利用上限内で統合ゲートウェイ経由のモデル推論を実行。',
      omnimux_hosted_read:
        '任意拡張：追加のホスト読み取り専用操作を実行（読み取り専用）。',
      omnimux_hosted_write: '任意拡張：追加のホスト書き込み・送信操作を実行。',
    },
  },
  trackBridge: {
    label: '3 つの連携トラック',
    links: [
      {
        kind: 'cli' as const,
        title: 'CLI と環境診断 (@omnimux/cli)',
        summary:
          'シェル実行、omnimux doctor 診断、バッチ処理向けの端末トラック。',
      },
      {
        kind: 'skills' as const,
        title: 'Agent Skills (Core 9 + Library 11)',
        summary:
          '主要ワークフロー手順書をローカル Agent の skill ディレクトリへ同期。',
      },
    ],
  },
  ctaTitle: 'Agent 連携を始める',
  ctaBody:
    'agents.md ガイドを読み込むか、コンソールでアカウントトークンを管理してください。',
  ctaButton: 'コンソールキー管理',
  agentsGuideLabel: 'agents.md を開く',
  faqTitle: 'よくある質問',
}

const MCP_STEPS: AgentStep[] = [
  {
    title: 'MCP エンドポイントまたはローカル接続',
    command:
      'claude mcp add --transport http omnimux https://omnimux.ai/api/mcp',
    body: 'Streamable HTTP 対応クライアントはそのまま接続でき、ローカル用途では omnimux mcp serve を使用できます。',
  },
  {
    title: 'ブラウザで権限と利用上限を承認',
    command: 'https://omnimux.ai/oauth/consent',
    body: 'OAuth 2.1 PKCE 画面で 14 種のスコープ、課金 API キー、1回・日次のクレジット上限を選択できます。',
    action: { label: '連携済み MCP クライアント管理', href: '/security' },
  },
  {
    title: '動作ツールと絞り込みを検証',
    command: 'claude mcp get omnimux\nomnimux mcp tools --surface curated',
    body: 'リモート HTTP は 7 ?toolsets= に分かれた 14 ツールを提供し、ローカル Stdio は標準 18 個のドメインツールと omnimux://skills/* を提供します（--toolsets、--read-only、--surface full 対応）。',
  },
]

export const ja: Record<'mcp' | 'cli' | 'skills', AgentPageContent> = {
  mcp: {
    ...SHELL,
    agentPromptTemplate:
      'https://omnimux.ai/agents.md を読み、{host} を OmniMux MCP に接続してください（HTTP OAuth 2.1 対応時は https://omnimux.ai/api/mcp、非対応時は @omnimux/cli ローカル Stdio 18 ツールを利用し疎通確認）。',
    path: AGENT_PATHS.ja.mcp,
    title: 'OmniMux MCP | HTTP OAuth 2.1 と Stdio',
    description:
      'Claude Code、Cursor、Codex、WorkBuddy を https://omnimux.ai/api/mcp（7 Toolset / 14 ツール）へ OAuth 2.1 接続、またはローカル Stdio を利用できます。',
    badge: 'MCP Streamable HTTP / OAuth 2.1 PKCE',
    h1: 'OmniMux MCP で AI クライアントをリサーチと制作ワークフローへ直結',
    subtitle:
      'OAuth 2.1 上限付き Streamable HTTP（7 Toolset / 14 ツール）と、標準 18 個のドメインツールやスキル資源を扱うローカル @omnimux/cli Stdio の両方式に対応します。',
    compatLead:
      'Claude Code、Codex、Cursor、WorkBuddy、OpenClaw でリモート HTTP OAuth 2.1 とローカル Stdio MCP の両方に対応します。',
    steps: MCP_STEPS,
    hubTitle: 'OmniMux MCP',
    hubSub: 'HTTP OAuth 2.1 / ローカル Stdio',
    flowCaps: [
      {
        title: 'OAuth 2.1 PKCE 上限管理',
        body: '1回・日次クレジット上限、API キー紐付け、/security で即時失効',
      },
      {
        title: '方式別の柔軟な絞り込み',
        body: 'リモート HTTP は ?toolsets=、ローカル Stdio は --toolsets / --read-only / --surface で調整',
      },
      {
        title: 'クラウド HTTP とローカル Stdio',
        body: '/api/mcp の 14 OAuth ツールと omnimux mcp serve の 18 ドメインツールを使い分け',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'MCP 実行例',
    tryHeading: '利用上限付き型安全ツール呼び出し',
    tryBody:
      'シナリオを切り替えて、リサーチ・人物生成・TikTok 下書き送信の実際の契約を確認できます。',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  cli: {
    ...SHELL,
    trackBridge: {
      label: '3 つの連携トラック',
      links: [
        {
          kind: 'mcp' as const,
          title: 'MCP プロトコル (14 / 18 ツール)',
          summary:
            'Claude Code、Codex、WorkBuddy を HTTP OAuth 2.1 またはローカル Stdio で直結。',
        },
        {
          kind: 'skills' as const,
          title: 'Agent Skills (20 パック)',
          summary: '9 Core + 11 Library の手順書をホスト環境へ同期。',
        },
      ],
    },
    path: AGENT_PATHS.ja.cli,
    title: 'OmniMux CLI | Agent 調査、動画と TikTok',
    description:
      '@omnimux/cli で 8 媒体 MP4 抽出、AI インフルエンサー造形や超解像、tiktok_direct 下書き、doctor 診断、ローカル Stdio MCP を実行。',
    badge: 'Agent-First CLI v0.9 / agents.md',
    h1: '調査、デジタル人物、TikTok 連携を 1 つの CLI から',
    subtitle:
      'Claude Code、Codex、Cursor、WorkBuddy 向けにデバイスコード認証、omnimux doctor、20 件の公式 Skills を備えています。',
    steps: CLI_STEPS,
    hubTitle: 'omnimux',
    hubSub: 'npm 導入 / doctor 診断',
    flowCaps: [
      {
        title: 'リサーチと MP4 抽出',
        body: '7 媒体の指標分析と 8 媒体 MP4 取得',
      },
      { title: 'インフルエンサー造形', body: 'styling、動画検査、HD 超解像' },
      {
        title: '直連下書きと共有',
        body: 'tiktok_direct 席枠と Inspiration 公開',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'コマンド実例',
    tryHeading: '実ルートに直結した検証済みコマンド',
    tryBody:
      'シナリオを切り替えて、8 文字以上 --request-id ルールに沿った CLI 呼び出しを確認できます。',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  skills: {
    ...SHELL,
    trackBridge: {
      label: '3 つの連携トラック',
      links: [
        {
          kind: 'mcp' as const,
          title: 'MCP プロトコル (14 / 18 ツール)',
          summary:
            'クラウド Streamable HTTP OAuth 2.1 またはローカル 18 ツール Stdio で接続。',
        },
        {
          kind: 'cli' as const,
          title: 'CLI と環境診断 (@omnimux/cli)',
          summary: 'スクリプト実行、デバイス認証、omnimux doctor 点検を実行。',
        },
      ],
    },
    path: AGENT_PATHS.ja.skills,
    title: 'OmniMux Skills | 9 Core + 11 Library',
    description:
      'npm install -g @omnimux/cli で 9 Core + 11 Library のフラットな Agent Skills を Claude Code や Codex に同期します。',
    badge: '20 Flat Skills / Multi-Host Sync',
    h1: 'フラット構成の公式 Skills をローカル Agent へ同期',
    subtitle:
      '既定 9 件の Core スキルでプロンプト肥大を抑え、omnimux doctor のリンク切れ検出とローカル Stdio MCP を標準装備。',
    steps: [SKILL_STEP, CLI_STEPS[1], CLI_STEPS[2]],
    hubTitle: 'OmniMux Skills',
    hubSub: '9 Core / 11 Library',
    flowCaps: [
      {
        title: 'ホスト別ディレクトリ同期',
        body: '--target claude/codex/workbuddy と --dir 対応',
      },
      {
        title: 'Core 9 + Library 11',
        body: '用途に応じて --only で単体追加可能',
      },
      {
        title: 'agents.md 自動導入',
        body: '仕様 URL を渡すだけで Agent が構築を完結',
      },
    ],
    cards: [...CORE_CARDS, ...SKILL_EXTRA_CARDS],
    tryTitle: 'スキル活用例',
    tryHeading: 'リンクや要件を渡せば適切な Skill を自動選択',
    tryBody:
      '書き込み系アクションは --dry-run による事前検証に対応しています。',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
}
