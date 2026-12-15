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
// fork: shared catalog copy for /tools hub and standalone utility pages.
// Kept free of React/JSX or '@/...' aliases so rsbuild.config.ts and
// site-metadata consume exact localized text without cycles.

import { STANDALONE_TOOL_PATHS, TOOLS_HUB_PATHS } from './catalog-paths'
import { TOOL_PATHS, type ToolLocale, type ToolPageContent } from './paths'

export type HubCategory = 'all' | 'creative' | 'image' | 'video'

export interface HubToolCardCopy {
  id: 'video' | 'photo' | 'transcript' | 'complianceTagger' | 'aiImageGenerator'
  category: Exclude<HubCategory, 'all'>
  title: string
  description: string
  href: string
  routeLabel: string
  icon: 'video' | 'img' | 'subs' | 'shield'
}

export interface ToolsHubPageCopy {
  path: string
  title: string
  description: string
  h1: string
  subtitle: string
  searchLabel: string
  searchPlaceholder: string
  emptyLabel: string
  categories: { key: HubCategory; label: string }[]
  tools: HubToolCardCopy[]
  studioTitle: string
  studioBody: string
  studioCta: string
}

export interface ComplianceTaggerPageContent extends ToolPageContent {
  modeWrite: string
  modeInspect: string
  dropTitle: string
  dropSub: string
  pickFiles: string
  runWrite: string
  runInspect: string
  clearFiles: string
  downloadFile: string
  queueTitle: string
  targetTagLabel: string
  emptyQueue: string
  colFile: string
  colFormat: string
  colStatus: string
  colAction: string
  statusMissing: string
  statusCompliant: string
  statusVerified: string
  statusAlreadyCompliant: string
  statusUnsupported: string
  statusFailed: string
  localNotice: string
}

export interface ImageGeneratorPreset {
  id: string
  label: string
  prompt: string
}

export interface ImageGeneratorPageContent extends ToolPageContent {
  modelLabel: string
  modelHint: string
  catalogLoading: string
  catalogError: string
  retryCatalog: string
  noModels: string
  presetsLabel: string
  presets: ImageGeneratorPreset[]
  promptLabel: string
  promptPlaceholder: string
  promptEmptyError: string
  referenceTitle: string
  referencePick: string
  referenceLimit: string
  referenceSizeLimit: string
  textOnlyNotice: string
  submitLabel: string
  signInToGenerate: string
  submittingLabel: string
  statusQueued: string
  statusRunning: string
  statusSucceeded: string
  statusFailed: string
  previewBeforeLabel: string
  previewAfterLabel: string
  previewSliderAria: string
  resultTitle: string
  resultEmpty: string
  downloadResult: string
  tagResultCta: string
}

export const TOOLS_HUB_PAGES: Record<ToolLocale, ToolsHubPageCopy> = {
  en: {
    path: TOOLS_HUB_PATHS.en,
    title: 'AI Content Tools | OmniMux',
    description:
      'Browser-ready content utilities for TikTok video, photo, and transcript extraction plus local Amazon AI disclosure tagging on OmniMux.',
    h1: 'AI Content Tools',
    subtitle:
      'Browser utilities for creator research, media extraction, and local compliance metadata.',
    searchLabel: 'Search tools',
    searchPlaceholder: 'Search by tool name or workflow',
    emptyLabel: 'No matching tools found.',
    categories: [
      { key: 'all', label: 'All' },
      { key: 'image', label: 'Image Creation' },
      { key: 'creative', label: 'Compliance & Creative' },
      { key: 'video', label: 'Media Parsing' },
    ],
    tools: [
      {
        id: 'aiImageGenerator',
        category: 'image',
        title: 'AI Image Generator',
        description:
          'Generate and edit commercial visuals using live gateway image models with automatic contract limits.',
        href: STANDALONE_TOOL_PATHS.en.aiImageGenerator,
        routeLabel: STANDALONE_TOOL_PATHS.en.aiImageGenerator,
        icon: 'img',
      },
      {
        id: 'video',
        category: 'video',
        title: 'TikTok Video Downloader',
        description:
          'Parse public TikTok links in your browser and save clean MP4 files.',
        href: TOOL_PATHS.en.video,
        routeLabel: TOOL_PATHS.en.video,
        icon: 'video',
      },
      {
        id: 'photo',
        category: 'video',
        title: 'TikTok Photo Downloader',
        description:
          'Extract full-resolution images from public TikTok photo carousels.',
        href: TOOL_PATHS.en.photo,
        routeLabel: TOOL_PATHS.en.photo,
        icon: 'img',
      },
      {
        id: 'transcript',
        category: 'video',
        title: 'TikTok Transcript Generator',
        description:
          'Extract timestamped captions, export TXT/SRT/VTT, and inspect script beats.',
        href: TOOL_PATHS.en.transcript,
        routeLabel: TOOL_PATHS.en.transcript,
        icon: 'subs',
      },
      {
        id: 'complianceTagger',
        category: 'creative',
        title: 'Amazon AI Compliance Tagger',
        description:
          'Write and read back XMP and IPTC contains-synthetic-performer tags locally.',
        href: STANDALONE_TOOL_PATHS.en.complianceTagger,
        routeLabel: STANDALONE_TOOL_PATHS.en.complianceTagger,
        icon: 'shield',
      },
    ],
    studioTitle: 'Turn references into campaign videos',
    studioBody:
      'Bring saved references into AI Influencer Studio to generate consistent characters and product clips.',
    studioCta: 'Open Studio',
  },
  'zh-CN': {
    path: TOOLS_HUB_PATHS['zh-CN'],
    title: 'AI 内容工具目录 | OmniMux',
    description:
      '汇集 TikTok 视频图文保存、字幕脚本提取与浏览器本地 Amazon AI 人像合规标记等单页实用工具，在浏览器中直接运行。',
    h1: 'AI 内容工具',
    subtitle:
      '围绕电商素材解析与本地合规处理的浏览器工具，无需安装插件即可直接使用。',
    searchLabel: '搜索工具',
    searchPlaceholder: '搜索工具名称或用途',
    emptyLabel: '未找到匹配工具。',
    categories: [
      { key: 'all', label: '全部' },
      { key: 'image', label: '图片创作' },
      { key: 'creative', label: '创意合规' },
      { key: 'video', label: '视频解析' },
    ],
    tools: [
      {
        id: 'aiImageGenerator',
        category: 'image',
        title: 'AI 图片生成',
        description:
          '接入网关现网活跃图像模型，自动匹配参考图数量、分辨率与画幅上限。',
        href: STANDALONE_TOOL_PATHS['zh-CN'].aiImageGenerator,
        routeLabel: STANDALONE_TOOL_PATHS['zh-CN'].aiImageGenerator,
        icon: 'img',
      },
      {
        id: 'video',
        category: 'video',
        title: 'TikTok 视频下载',
        description: '粘贴公开 TikTok 视频链接，解析并保存干净 MP4 文件。',
        href: TOOL_PATHS['zh-CN'].video,
        routeLabel: TOOL_PATHS['zh-CN'].video,
        icon: 'video',
      },
      {
        id: 'photo',
        category: 'video',
        title: 'TikTok 图文下载',
        description: '按帖子顺序提取公开 TikTok 图文原图并支持打包下载。',
        href: TOOL_PATHS['zh-CN'].photo,
        routeLabel: TOOL_PATHS['zh-CN'].photo,
        icon: 'img',
      },
      {
        id: 'transcript',
        category: 'video',
        title: 'TikTok 字幕提取',
        description: '提取多语种时间轴字幕、导出 TXT/SRT/VTT 并支持脚本拆解。',
        href: TOOL_PATHS['zh-CN'].transcript,
        routeLabel: TOOL_PATHS['zh-CN'].transcript,
        icon: 'subs',
      },
      {
        id: 'complianceTagger',
        category: 'creative',
        title: 'Amazon AI 人像合规标记',
        description:
          '在浏览器本地写入 XMP 与 IPTC 合规关键词并即时回读验证，文件不上传。',
        href: STANDALONE_TOOL_PATHS['zh-CN'].complianceTagger,
        routeLabel: STANDALONE_TOOL_PATHS['zh-CN'].complianceTagger,
        icon: 'shield',
      },
    ],
    studioTitle: '把参考素材带入 AI 网红工作室',
    studioBody:
      '将解析出的口播脚本与镜头参考继续复刻为属于你自己的品牌商品视频。',
    studioCta: '打开 AI 网红工作室',
  },
  'zh-TW': {
    path: TOOLS_HUB_PATHS['zh-TW'],
    title: 'AI 內容工具目錄 | OmniMux',
    description:
      '集中提供 TikTok 影片圖文下載、字幕提取與瀏覽器本地 Amazon AI 人像合規標記等單頁工具。',
    h1: 'AI 內容工具',
    subtitle: '專注電商素材解析與本地合規標記的瀏覽器工具。',
    searchLabel: '搜尋工具',
    searchPlaceholder: '搜尋工具名稱或用途',
    emptyLabel: '找不到符合條件的工具。',
    categories: [
      { key: 'all', label: '全部' },
      { key: 'image', label: '圖片創作' },
      { key: 'creative', label: '創意合規' },
      { key: 'video', label: '影片解析' },
    ],
    tools: [
      {
        id: 'aiImageGenerator',
        category: 'image',
        title: 'AI 圖片生成',
        description:
          '串接閘道現網圖像模型，依模型契約自動套用參考圖數量、解析度與比例限制。',
        href: STANDALONE_TOOL_PATHS['zh-TW'].aiImageGenerator,
        routeLabel: STANDALONE_TOOL_PATHS['zh-TW'].aiImageGenerator,
        icon: 'img',
      },
      {
        id: 'video',
        category: 'video',
        title: 'TikTok 影片下載',
        description: '貼上公開 TikTok 連結，解析並保存乾淨 MP4 檔案。',
        href: TOOL_PATHS['zh-TW'].video,
        routeLabel: TOOL_PATHS['zh-TW'].video,
        icon: 'video',
      },
      {
        id: 'photo',
        category: 'video',
        title: 'TikTok 圖文下載',
        description: '按貼文順序保存公開 TikTok 圖文原始圖片。',
        href: TOOL_PATHS['zh-TW'].photo,
        routeLabel: TOOL_PATHS['zh-TW'].photo,
        icon: 'img',
      },
      {
        id: 'transcript',
        category: 'video',
        title: 'TikTok 字幕提取',
        description: '提取時間軸字幕並匯出 TXT、SRT 與 VTT 格式。',
        href: TOOL_PATHS['zh-TW'].transcript,
        routeLabel: TOOL_PATHS['zh-TW'].transcript,
        icon: 'subs',
      },
      {
        id: 'complianceTagger',
        category: 'creative',
        title: 'Amazon AI 人像合規標記',
        description:
          '在瀏覽器本地寫入 XMP 與 IPTC 合規標籤並即時回讀驗證，檔案不上傳。',
        href: STANDALONE_TOOL_PATHS['zh-TW'].complianceTagger,
        routeLabel: STANDALONE_TOOL_PATHS['zh-TW'].complianceTagger,
        icon: 'shield',
      },
    ],
    studioTitle: '將素材帶入 AI 網紅工作室',
    studioBody: '使用自訂角色與商品素材繼續產製品牌帶貨短片。',
    studioCta: '前往 AI 網紅工作室',
  },
  ja: {
    path: TOOLS_HUB_PATHS.ja,
    title: 'AI コンテンツツール | OmniMux',
    description:
      'TikTok 動画・画像保存、字幕抽出、ブラウザ内完結の Amazon AI 開示タグ付与ツールをまとめたページです。',
    h1: 'AI コンテンツツール',
    subtitle:
      '素材解析とコンプライアンス確認をブラウザだけで実行できる実用ツール集です。',
    searchLabel: 'ツール検索',
    searchPlaceholder: 'ツール名や用途で検索',
    emptyLabel: '該当するツールはありません。',
    categories: [
      { key: 'all', label: 'すべて' },
      { key: 'image', label: '画像生成' },
      { key: 'creative', label: 'クリエイティブ・規約' },
      { key: 'video', label: 'メディア解析' },
    ],
    tools: [
      {
        id: 'aiImageGenerator',
        category: 'image',
        title: 'AI 画像生成',
        description:
          '稼働中の画像モデルを切り替えながら、参照画像枚数や比率を契約仕様に合わせて生成します。',
        href: STANDALONE_TOOL_PATHS.ja.aiImageGenerator,
        routeLabel: STANDALONE_TOOL_PATHS.ja.aiImageGenerator,
        icon: 'img',
      },
      {
        id: 'video',
        category: 'video',
        title: 'TikTok 動画ダウンロード',
        description: '公開リンクから MP4 動画をブラウザ上で取得します。',
        href: TOOL_PATHS.ja.video,
        routeLabel: TOOL_PATHS.ja.video,
        icon: 'video',
      },
      {
        id: 'photo',
        category: 'video',
        title: 'TikTok 画像ダウンロード',
        description: '公開カルーセル投稿の元画像を順番通りに保存します。',
        href: TOOL_PATHS.ja.photo,
        routeLabel: TOOL_PATHS.ja.photo,
        icon: 'img',
      },
      {
        id: 'transcript',
        category: 'video',
        title: 'TikTok 字幕抽出',
        description:
          'タイムライン付き字幕を抽出して TXT/SRT/VTT で書き出します。',
        href: TOOL_PATHS.ja.transcript,
        routeLabel: TOOL_PATHS.ja.transcript,
        icon: 'subs',
      },
      {
        id: 'complianceTagger',
        category: 'creative',
        title: 'Amazon AI 人物開示タグ',
        description:
          'XMP と IPTC に contains-synthetic-performer をローカル書き込みし再読込検証します。',
        href: STANDALONE_TOOL_PATHS.ja.complianceTagger,
        routeLabel: STANDALONE_TOOL_PATHS.ja.complianceTagger,
        icon: 'shield',
      },
    ],
    studioTitle: '参考素材から商品動画を制作',
    studioBody:
      '抽出した台本や素材をもとに AI インフルエンサー動画を生成します。',
    studioCta: 'AI インフルエンサースタジオ',
  },
  es: {
    path: TOOLS_HUB_PATHS.es,
    title: 'Herramientas de contenido IA | OmniMux',
    description:
      'Utilidades en navegador para analizar enlaces de TikTok, extraer subtítulos y escribir metadatos locales Amazon AI.',
    h1: 'Herramientas de contenido IA',
    subtitle:
      'Utilidades directas en navegador para análisis de contenido y metadatos de cumplimiento.',
    searchLabel: 'Buscar herramientas',
    searchPlaceholder: 'Buscar por nombre o función',
    emptyLabel: 'No se encontraron herramientas.',
    categories: [
      { key: 'all', label: 'Todas' },
      { key: 'image', label: 'Creación de imagen' },
      { key: 'creative', label: 'Cumplimiento y diseño' },
      { key: 'video', label: 'Análisis multimedia' },
    ],
    tools: [
      {
        id: 'aiImageGenerator',
        category: 'image',
        title: 'Generador de Imágenes IA',
        description:
          'Genera o edita imágenes comerciales ajustando referencias y formatos según el contrato de cada modelo.',
        href: STANDALONE_TOOL_PATHS.es.aiImageGenerator,
        routeLabel: STANDALONE_TOOL_PATHS.es.aiImageGenerator,
        icon: 'img',
      },
      {
        id: 'video',
        category: 'video',
        title: 'Descargador de vídeos TikTok',
        description:
          'Analiza enlaces públicos y guarda archivos MP4 en el navegador.',
        href: TOOL_PATHS.es.video,
        routeLabel: TOOL_PATHS.es.video,
        icon: 'video',
      },
      {
        id: 'photo',
        category: 'video',
        title: 'Descargador de fotos TikTok',
        description: 'Guarda imágenes originales de publicaciones públicas.',
        href: TOOL_PATHS.es.photo,
        routeLabel: TOOL_PATHS.es.photo,
        icon: 'img',
      },
      {
        id: 'transcript',
        category: 'video',
        title: 'Extractor de subtítulos TikTok',
        description: 'Extrae subtítulos con marca temporal en TXT, SRT o VTT.',
        href: TOOL_PATHS.es.transcript,
        routeLabel: TOOL_PATHS.es.transcript,
        icon: 'subs',
      },
      {
        id: 'complianceTagger',
        category: 'creative',
        title: 'Etiquetador IA Amazon',
        description:
          'Escribe y verifica en local metadatos XMP e IPTC sin subir archivos.',
        href: STANDALONE_TOOL_PATHS.es.complianceTagger,
        routeLabel: STANDALONE_TOOL_PATHS.es.complianceTagger,
        icon: 'shield',
      },
    ],
    studioTitle: 'Convierte referencias en vídeos de producto',
    studioBody:
      'Lleva tus guiones y referencias a AI Influencer Studio para producir contenido de marca.',
    studioCta: 'Abrir AI Influencer Studio',
  },
  id: {
    path: TOOLS_HUB_PATHS.id,
    title: 'Alat Konten AI | OmniMux',
    description:
      'Utilitas browser untuk mengunduh media TikTok, menyalin transkrip, serta menandai metadata kepatuhan AI Amazon secara lokal.',
    h1: 'Alat Konten AI',
    subtitle:
      'Alat praktis di browser untuk riset kreator, ekstraksi media, dan penandaan kepatuhan lokal.',
    searchLabel: 'Cari alat',
    searchPlaceholder: 'Cari nama alat atau fungsi',
    emptyLabel: 'Tidak ada alat yang cocok.',
    categories: [
      { key: 'all', label: 'Semua' },
      { key: 'image', label: 'Kreasi Gambar' },
      { key: 'creative', label: 'Kepatuhan & Kreatif' },
      { key: 'video', label: 'Analisis Media' },
    ],
    tools: [
      {
        id: 'aiImageGenerator',
        category: 'image',
        title: 'Generator Gambar AI',
        description:
          'Buat dan edit visual produk dengan model aktif gateway serta batas referensi sesuai kontrak model.',
        href: STANDALONE_TOOL_PATHS.id.aiImageGenerator,
        routeLabel: STANDALONE_TOOL_PATHS.id.aiImageGenerator,
        icon: 'img',
      },
      {
        id: 'video',
        category: 'video',
        title: 'Pengunduh Video TikTok',
        description: 'Simpan MP4 dari tautan video publik TikTok di browser.',
        href: TOOL_PATHS.id.video,
        routeLabel: TOOL_PATHS.id.video,
        icon: 'video',
      },
      {
        id: 'photo',
        category: 'video',
        title: 'Pengunduh Foto TikTok',
        description: 'Ekstrak gambar asli dari unggahan foto publik TikTok.',
        href: TOOL_PATHS.id.photo,
        routeLabel: TOOL_PATHS.id.photo,
        icon: 'img',
      },
      {
        id: 'transcript',
        category: 'video',
        title: 'Generator Transkrip TikTok',
        description:
          'Ekstrak teks dan kode waktu ke format TXT, SRT, atau VTT.',
        href: TOOL_PATHS.id.transcript,
        routeLabel: TOOL_PATHS.id.transcript,
        icon: 'subs',
      },
      {
        id: 'complianceTagger',
        category: 'creative',
        title: 'Penanda Kepatuhan AI Amazon',
        description:
          'Tulis dan verifikasi metadata XMP serta IPTC secara lokal tanpa unggah file.',
        href: STANDALONE_TOOL_PATHS.id.complianceTagger,
        routeLabel: STANDALONE_TOOL_PATHS.id.complianceTagger,
        icon: 'shield',
      },
    ],
    studioTitle: 'Ubah referensi menjadi video produk',
    studioBody:
      'Lanjutkan ke AI Influencer Studio untuk membuat karakter dan video pemasaran.',
    studioCta: 'Buka AI Influencer Studio',
  },
}

export const COMPLIANCE_TAGGER_PAGES: Record<
  ToolLocale,
  { complianceTagger: ComplianceTaggerPageContent }
> = {
  en: {
    complianceTagger: {
      path: STANDALONE_TOOL_PATHS.en.complianceTagger,
      title: 'Amazon AI Disclosure Tagger | OmniMux',
      description:
        'Runs locally in your browser to write and verify XMP and IPTC contains-synthetic-performer metadata in JPG, PNG, MP4, MOV, and M4V files.',
      h1: 'Amazon AI Compliance Tagger',
      subtitle:
        'Write and inspect contains-synthetic-performer metadata locally in your browser without uploading media.',
      modeWrite: 'Write & verify',
      modeInspect: 'Inspect only',
      dropTitle: 'Drop or select JPG, PNG, MP4, MOV, or M4V files',
      dropSub:
        'All metadata reading and writing executes locally in browser memory.',
      pickFiles: 'Select files',
      runWrite: 'Write compliance tag',
      runInspect: 'Inspect files',
      clearFiles: 'Clear queue',
      downloadFile: 'Download',
      queueTitle: 'Files queue',
      targetTagLabel: 'Required keyword: contains-synthetic-performer',
      emptyQueue: 'Select one or more image or video files to inspect or tag.',
      colFile: 'File',
      colFormat: 'Format',
      colStatus: 'Status',
      colAction: 'Action',
      statusMissing: 'Tag missing',
      statusCompliant: 'Tag present',
      statusVerified: 'Written and verified',
      statusAlreadyCompliant: 'Already compliant',
      statusUnsupported: 'Unsupported or invalid file',
      statusFailed: 'Write failed',
      localNotice: 'Files never leave your browser.',
      stepsTitle: 'Three steps to tag media locally',
      steps: [
        {
          title: 'Add media files',
          body: 'Drop JPG, PNG, MP4, MOV, or M4V creatives into the local browser queue.',
        },
        {
          title: 'Write or inspect metadata',
          body: 'Inject XMP dc:subject and JPEG IPTC keywords in memory with automatic read-back checks.',
        },
        {
          title: 'Save verified outputs',
          body: 'Download each verified asset directly with timestamps and media streams preserved.',
        },
      ],
      faqTitle: 'Frequently asked questions',
      faq: [
        {
          q: 'Are files uploaded to any server?',
          a: 'No. Binary header parsing, metadata injection, and read-back verification all run locally in browser memory.',
        },
        {
          q: 'Which formats and metadata boxes are supported?',
          a: 'JPEG writes both Adobe XMP (APP1 dc:subject) and Photoshop IPTC Keywords (APP13 0x0404); PNG writes an uncompressed XML:com.adobe.xmp iTXt chunk; MP4, MOV, and M4V append a trailing Adobe XMP UUID box without shifting media offsets.',
        },
        {
          q: 'Why does JPEG write both XMP and IPTC?',
          a: 'Different ingestion validators check dc:subject in XMP or IPTC 2:25 Keywords. Writing both keeps existing assets readable across tools.',
        },
        {
          q: 'Will video frames or quality be re-encoded?',
          a: 'No. Compressed image scan data and MP4 mdat video streams remain untouched.',
        },
      ],
      related: [
        { label: 'All Tools', href: TOOLS_HUB_PATHS.en },
        { label: 'TikTok Video Downloader', href: TOOL_PATHS.en.video },
        { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
      ],
    },
  },
  'zh-CN': {
    complianceTagger: {
      path: STANDALONE_TOOL_PATHS['zh-CN'].complianceTagger,
      title: 'Amazon AI 人像合规标记 | OmniMux',
      description:
        '在浏览器本地为 JPG、PNG、MP4、MOV、M4V 写入 XMP 与 IPTC 合规关键词 contains-synthetic-performer 并自动回读验真，文件不上传服务器。',
      h1: 'Amazon AI 人像合规标记',
      subtitle:
        '在浏览器本地为图片与视频写入 contains-synthetic-performer 元数据并回读验证，文件不上传。',
      modeWrite: '写入并验真',
      modeInspect: '仅查验标记',
      dropTitle: '拖入或选择 JPG、PNG、MP4、MOV、M4V 文件',
      dropSub: '全部二进制解析、写入与回读均在浏览器内存中完成。',
      pickFiles: '选择本地文件',
      runWrite: '写入合规标记',
      runInspect: '开始查验文件',
      clearFiles: '清空列表',
      downloadFile: '下载文件',
      queueTitle: '待处理文件',
      targetTagLabel: '目标标签：contains-synthetic-performer',
      emptyQueue: '请先选择需要检查或写入标记的本地图片与视频文件。',
      colFile: '文件名',
      colFormat: '格式',
      colStatus: '合规状态',
      colAction: '操作',
      statusMissing: '缺少合规标记',
      statusCompliant: '已含合规标记',
      statusVerified: '已写入并回读通过',
      statusAlreadyCompliant: '原文件已合规',
      statusUnsupported: '格式不支持或文件损坏',
      statusFailed: '写入失败',
      localNotice: '全部处理在本机浏览器完成，不会上传任何文件。',
      stepsTitle: '三步完成本地合规标记',
      steps: [
        {
          title: '加入媒体文件',
          body: '支持批量选入 JPG、PNG 图片与 MP4、MOV、M4V 视频，先读取当前标记状态。',
        },
        {
          title: '本地写入并回读',
          body: '向 JPEG 双写 XMP 与 IPTC，向 PNG 写入 XMP iTXt 块，向 MP4/MOV/M4V 追加尾部 XMP UUID 盒，随后立刻回读核验。',
        },
        {
          title: '下载已验真文件',
          body: '确认状态变为「已写入并回读通过」后直接保存至本机。',
        },
      ],
      faqTitle: '常见问题',
      faq: [
        {
          q: '文件会上传到服务器吗？',
          a: '不会。所有字节读取、XMP/IPTC 写入与回读核验全部在您的浏览器内存中执行，无网络上传行为。',
        },
        {
          q: '为什么 JPEG 会同时写入 XMP 与 IPTC？',
          a: '不同审核系统会读取 APP1 XMP 的 dc:subject 或 APP13 Photoshop 0x0404 的 IPTC 2:25 关键词，双写可确保兼容性。',
        },
        {
          q: '写入过程会重新编码或压缩画质吗？',
          a: '不会。JPEG 扫描流、PNG 像素块与 MP4 的音视频轨道字节保持原样，MP4 中若原有前置 XMP 盒子会就地转为空闲盒以保护帧偏移。',
        },
        {
          q: '支持哪些文件格式？',
          a: '支持 JPEG（.jpg/.jpeg）、PNG（.png）以及基于 ISO BMFF 的 .mp4、.mov、.m4v 文件。',
        },
      ],
      related: [
        { label: '全部工具', href: TOOLS_HUB_PATHS['zh-CN'] },
        { label: 'TikTok 视频下载', href: TOOL_PATHS['zh-CN'].video },
        { label: 'AI 网红工作室', href: '/ai-influencer-studio' },
      ],
    },
  },
  'zh-TW': {
    complianceTagger: {
      path: STANDALONE_TOOL_PATHS['zh-TW'].complianceTagger,
      title: 'Amazon AI 人像合規標記 | OmniMux',
      description:
        '在瀏覽器本地為 JPG、PNG、MP4、MOV、M4V 寫入 XMP 與 IPTC 合規標籤 contains-synthetic-performer 並即時回讀驗證。',
      h1: 'Amazon AI 人像合規標記',
      subtitle:
        '在瀏覽器本地寫入 contains-synthetic-performer 中繼資料並回讀驗證，檔案不上傳。',
      modeWrite: '寫入並驗真',
      modeInspect: '僅查驗標記',
      dropTitle: '拖入或選擇 JPG、PNG、MP4、MOV、M4V 檔案',
      dropSub: '所有位元組讀寫皆在本機瀏覽器記憶體執行。',
      pickFiles: '選擇本機檔案',
      runWrite: '寫入合規標記',
      runInspect: '開始查驗檔案',
      clearFiles: '清空清單',
      downloadFile: '下載檔案',
      queueTitle: '待處理檔案',
      targetTagLabel: '目標關鍵字：contains-synthetic-performer',
      emptyQueue: '請先選取圖片或影片檔案以檢查或寫入合規標記。',
      colFile: '檔名',
      colFormat: '格式',
      colStatus: '合規狀態',
      colAction: '操作',
      statusMissing: '缺少合規標記',
      statusCompliant: '已含合規標記',
      statusVerified: '已寫入並回讀通過',
      statusAlreadyCompliant: '原檔案已合規',
      statusUnsupported: '格式不支援或檔案損毀',
      statusFailed: '寫入失敗',
      localNotice: '所有處理皆於本機瀏覽器執行。',
      stepsTitle: '三步完成本地合規標記',
      steps: [
        {
          title: '選取媒體檔案',
          body: '載入 JPG、PNG、MP4、MOV 或 M4V 檔案至本地佇列。',
        },
        {
          title: '本地寫入與回讀',
          body: '寫入 XMP dc:subject 與 JPEG IPTC 關鍵字並立即回讀確認。',
        },
        {
          title: '下載已驗證檔案',
          body: '不經重新壓縮直接保存包含合規中繼資料的檔案。',
        },
      ],
      faqTitle: '常見問題',
      faq: [
        {
          q: '檔案會上傳到任何伺服器嗎？',
          a: '不會，所有解析、寫入與回讀都在瀏覽器記憶體本地完成。',
        },
        {
          q: '寫入標籤是否會影響畫質或編碼？',
          a: '不會，影像像素與影片串流保持原始位元組不變。',
        },
      ],
      related: [
        { label: '全部工具', href: TOOLS_HUB_PATHS['zh-TW'] },
        { label: 'TikTok 影片下載', href: TOOL_PATHS['zh-TW'].video },
        { label: 'AI 網紅工作室', href: '/ai-influencer-studio' },
      ],
    },
  },
  ja: {
    complianceTagger: {
      path: STANDALONE_TOOL_PATHS.ja.complianceTagger,
      title: 'Amazon AI 人物開示タグ | OmniMux',
      description:
        'JPG、PNG、MP4、MOV、M4V に XMP と IPTC の contains-synthetic-performer タグをブラウザ内で書き込み・再検証します。',
      h1: 'Amazon AI 人物開示タグ付与',
      subtitle:
        'ファイルをサーバーへ送信せず、ブラウザ内で contains-synthetic-performer メタデータを書き込み検証します。',
      modeWrite: '書き込み・検証',
      modeInspect: '検査のみ',
      dropTitle: 'JPG / PNG / MP4 / MOV / M4V ファイルを追加',
      dropSub:
        '解析と書き込みはすべてブラウザのメモリ上でローカル実行されます。',
      pickFiles: 'ファイルを選択',
      runWrite: 'コンプライアンスタグを書き込む',
      runInspect: 'ファイルを検査',
      clearFiles: '一覧をクリア',
      downloadFile: 'ダウンロード',
      queueTitle: '処理キュー',
      targetTagLabel: '対象キーワード：contains-synthetic-performer',
      emptyQueue:
        '検査またはタグ付けする画像・動画ファイルを選択してください。',
      colFile: 'ファイル名',
      colFormat: '形式',
      colStatus: '状態',
      colAction: '操作',
      statusMissing: 'タグ未設定',
      statusCompliant: 'タグ検出済み',
      statusVerified: '書き込み・再読込検証済み',
      statusAlreadyCompliant: '設定済み',
      statusUnsupported: '非対応または破損ファイル',
      statusFailed: '書き込み失敗',
      localNotice: 'ファイルは外部へ送信されません。',
      stepsTitle: '3 ステップでローカル付与',
      steps: [
        {
          title: 'ファイルを追加',
          body: 'JPG、PNG、MP4、MOV、M4V ファイルをブラウザに読み込みます。',
        },
        {
          title: 'メタデータ書き込みと再検証',
          body: 'XMP dc:subject と JPEG IPTC をメモリ上で書き込み、直後に再読込して確認します。',
        },
        {
          title: '検証済みファイルを保存',
          body: '再エンコードなしでメタデータ付きファイルをダウンロードします。',
        },
      ],
      faqTitle: 'よくある質問',
      faq: [
        {
          q: 'ファイルはサーバーにアップロードされますか？',
          a: 'いいえ。バイナリの読み書きと検証はすべてブラウザ内で完結します。',
        },
        {
          q: '画質や映像データに影響はありますか？',
          a: 'ありません。画像データや動画トラックは再圧縮せず保持します。',
        },
      ],
      related: [
        { label: 'すべてのツール', href: TOOLS_HUB_PATHS.ja },
        { label: 'TikTok 動画ダウンロード', href: TOOL_PATHS.ja.video },
        { label: 'AI インフルエンサースタジオ', href: '/ai-influencer-studio' },
      ],
    },
  },
  es: {
    complianceTagger: {
      path: STANDALONE_TOOL_PATHS.es.complianceTagger,
      title: 'Etiquetador IA Amazon | OmniMux',
      description:
        'Se ejecuta en el navegador para escribir y verificar metadatos XMP e IPTC contains-synthetic-performer en JPG, PNG, MP4, MOV y M4V.',
      h1: 'Etiquetador IA Amazon',
      subtitle:
        'Escribe y verifica en tu navegador la etiqueta contains-synthetic-performer sin subir archivos.',
      modeWrite: 'Escribir y verificar',
      modeInspect: 'Solo inspeccionar',
      dropTitle: 'Selecciona archivos JPG, PNG, MP4, MOV o M4V',
      dropSub:
        'Todo el procesamiento binario ocurre en la memoria del navegador.',
      pickFiles: 'Elegir archivos',
      runWrite: 'Escribir etiqueta',
      runInspect: 'Inspeccionar archivos',
      clearFiles: 'Vaciar cola',
      downloadFile: 'Descargar',
      queueTitle: 'Cola de archivos',
      targetTagLabel: 'Palabra clave: contains-synthetic-performer',
      emptyQueue:
        'Elige una o más imágenes o vídeos para verificar o etiquetar.',
      colFile: 'Archivo',
      colFormat: 'Formato',
      colStatus: 'Estado',
      colAction: 'Acción',
      statusMissing: 'Sin etiqueta',
      statusCompliant: 'Etiqueta presente',
      statusVerified: 'Escrito y verificado',
      statusAlreadyCompliant: 'Ya cumplía',
      statusUnsupported: 'Formato no compatible',
      statusFailed: 'Error al escribir',
      localNotice: 'Ningún archivo sale de tu navegador.',
      stepsTitle: 'Tres pasos para etiquetar en local',
      steps: [
        {
          title: 'Añadir archivos',
          body: 'Carga archivos JPG, PNG, MP4, MOV o M4V directamente en el navegador.',
        },
        {
          title: 'Escribir y leer de vuelta',
          body: 'Inyecta XMP dc:subject e IPTC en JPEG con comprobación inmediata.',
        },
        {
          title: 'Guardar resultado',
          body: 'Descarga los archivos verificados sin recodificar vídeo ni imagen.',
        },
      ],
      faqTitle: 'Preguntas frecuentes',
      faq: [
        {
          q: '¿Se suben mis archivos a algún servidor?',
          a: 'No. La lectura y escritura binaria se ejecuta exclusivamente en tu navegador.',
        },
        {
          q: '¿Se recomprime la imagen o el vídeo?',
          a: 'No. Los flujos de píxeles y audio/vídeo permanecen intactos.',
        },
      ],
      related: [
        { label: 'Todas las herramientas', href: TOOLS_HUB_PATHS.es },
        { label: 'Descargador de vídeos de TikTok', href: TOOL_PATHS.es.video },
        { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
      ],
    },
  },
  id: {
    complianceTagger: {
      path: STANDALONE_TOOL_PATHS.id.complianceTagger,
      title: 'Penanda Kepatuhan AI Amazon | OmniMux',
      description:
        'Berjalan lokal di browser untuk menulis serta memverifikasi metadata XMP dan IPTC contains-synthetic-performer di JPG, PNG, MP4, MOV, dan M4V.',
      h1: 'Penanda Kepatuhan AI Amazon',
      subtitle:
        'Tulis dan periksa metadata contains-synthetic-performer secara lokal tanpa mengunggah file.',
      modeWrite: 'Tulis & verifikasi',
      modeInspect: 'Periksa saja',
      dropTitle: 'Pilih atau lepas file JPG, PNG, MP4, MOV, atau M4V',
      dropSub:
        'Seluruh proses baca dan tulis biner berjalan lokal di memori browser.',
      pickFiles: 'Pilih file',
      runWrite: 'Tulis tag kepatuhan',
      runInspect: 'Periksa file',
      clearFiles: 'Kosongkan daftar',
      downloadFile: 'Unduh',
      queueTitle: 'Antrean file',
      targetTagLabel: 'Kata kunci target: contains-synthetic-performer',
      emptyQueue: 'Pilih gambar atau video untuk diperiksa atau diberi tag.',
      colFile: 'Nama file',
      colFormat: 'Format',
      colStatus: 'Status',
      colAction: 'Tindakan',
      statusMissing: 'Tag belum ada',
      statusCompliant: 'Tag tersedia',
      statusVerified: 'Ditulis & terverifikasi',
      statusAlreadyCompliant: 'Sudah patuh',
      statusUnsupported: 'Format tidak didukung',
      statusFailed: 'Gagal menulis',
      localNotice: 'File tidak pernah meninggalkan browser.',
      stepsTitle: 'Tiga langkah penandaan lokal',
      steps: [
        {
          title: 'Masukkan file media',
          body: 'Pilih gambar JPG/PNG atau video MP4/MOV/M4V ke antrean browser.',
        },
        {
          title: 'Tulis dan baca ulang',
          body: 'Suntikkan XMP dc:subject dan IPTC JPEG lalu periksa ulang secara otomatis.',
        },
        {
          title: 'Simpan hasil terverifikasi',
          body: 'Unduh file dengan kualitas gambar dan video asli tetap utuh.',
        },
      ],
      faqTitle: 'Pertanyaan umum',
      faq: [
        {
          q: 'Apakah file diunggah ke server?',
          a: 'Tidak. Pembacaan header dan penulisan metadata berlangsung 100% lokal di memori browser.',
        },
        {
          q: 'Apakah kualitas media berkurang?',
          a: 'Tidak. Stream gambar maupun trek video MP4 tidak dikompresi ulang.',
        },
      ],
      related: [
        { label: 'Semua alat', href: TOOLS_HUB_PATHS.id },
        { label: 'Pengunduh Video TikTok', href: TOOL_PATHS.id.video },
        { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
      ],
    },
  },
}

export const IMAGE_GENERATOR_PAGES: Record<
  ToolLocale,
  ImageGeneratorPageContent
> = {
  en: {
    path: STANDALONE_TOOL_PATHS.en.aiImageGenerator,
    title: 'AI Image Generator | OmniMux',
    description:
      'Generate and edit visuals with live gateway image models, automatic contract reference limits, and before-after studio preview.',
    h1: 'AI Image Generator',
    subtitle:
      'Switch across live gateway image models with automatic reference limits, aspect ratios, and output formats.',
    modelLabel: 'Generation model',
    modelHint: 'Only live gateway image models are listed.',
    catalogLoading: 'Loading live image models...',
    catalogError: 'Could not load active image models from the gateway.',
    retryCatalog: 'Retry',
    noModels: 'No active image models are available right now.',
    presetsLabel: 'Prompt presets',
    presets: [
      {
        id: 'product',
        label: 'Product hero',
        prompt:
          'Frosted amber glass serum dropper bottle on dark slate stone, crisp rim lighting, soft overhead diffuser, clean commercial skincare composition.',
      },
      {
        id: 'portrait',
        label: 'Studio portrait',
        prompt:
          'Editorial studio portrait in minimalist neutral trench coat, directional key light, natural skin texture, shallow depth of field.',
      },
      {
        id: 'edit',
        label: 'Detail retouch',
        prompt:
          'Preserve subject shape and label typography accurately while replacing background with brushed matte studio surface and soft contact shadow.',
      },
    ],
    promptLabel: 'Prompt',
    promptPlaceholder:
      'Describe subject, lighting, framing, and surface details',
    promptEmptyError: 'Please enter a prompt before generating.',
    referenceTitle: 'Reference images',
    referencePick: 'Add reference images',
    referenceLimit: 'Accepted count: up to {max} images',
    referenceSizeLimit: 'Max {size} MB per file',
    textOnlyNotice:
      'This model runs text-to-image only; reference image upload is disabled for this route.',
    submitLabel: 'Generate image',
    signInToGenerate: 'Sign in to generate',
    submittingLabel: 'Generating...',
    statusQueued: 'Task queued on gateway...',
    statusRunning: 'Generating image...',
    statusSucceeded: 'Generation complete',
    statusFailed: 'Generation failed',
    previewBeforeLabel: 'Input sketch / reference',
    previewAfterLabel: 'Rendered studio preview',
    previewSliderAria: 'Compare before and after image studio preview',
    resultTitle: 'Preview & output',
    resultEmpty:
      'Adjust model parameters and click Generate image to run on the live gateway.',
    downloadResult: 'Download image',
    tagResultCta: 'Add Amazon AI Compliance Tag',
    stepsTitle: 'Three steps to generate',
    steps: [
      {
        title: 'Pick a live image model',
        body: 'Controls automatically adapt ratios, resolution tiers, output formats, and reference upload caps to each model contract.',
      },
      {
        title: 'Write prompt and add optional references',
        body: 'Use text prompts alone or upload product/portrait reference photos when supported by the selected model.',
      },
      {
        title: 'Review and export',
        body: 'Download generated images or open the Amazon AI compliance tagger to embed disclosure metadata.',
      },
    ],
    faqTitle: 'Frequently asked questions',
    faq: [
      {
        q: 'Which image models and endpoints are used?',
        a: 'This page reads live image models from the gateway pricing catalog and submits directly to the standard image generation and edit endpoints.',
      },
      {
        q: 'Why does the reference upload area change per model?',
        a: 'Text-only models omit image inputs, while edit-capable models enforce exact max reference counts and per-file size ceilings declared by each contract.',
      },
      {
        q: 'Can I configure parameters before signing in?',
        a: 'Yes. Selecting Sign in to generate saves your chosen model, prompt, and parameters in session storage and returns you right back to this page.',
      },
    ],
    related: [
      { label: 'All tools', href: TOOLS_HUB_PATHS.en },
      {
        label: 'Amazon AI Compliance Tagger',
        href: STANDALONE_TOOL_PATHS.en.complianceTagger,
      },
      { label: 'Model Pricing', href: '/pricing' },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
    ],
  },
  'zh-CN': {
    path: STANDALONE_TOOL_PATHS['zh-CN'].aiImageGenerator,
    title: 'AI 图片生成器 | OmniMux',
    description:
      '接入 OmniMux 现网活跃图像生成模型，自动匹配参考图上限、画幅比例与格式，支持匿名预填与登录后生成对比。',
    h1: 'AI 图片生成',
    subtitle:
      '直接对接网关现网活跃图像渠道，按所选模型实时约束参考图数量、分辨率与输出格式。',
    modelLabel: '生成模型',
    modelHint: '仅展示当前网关活跃图像模型。',
    catalogLoading: '正在加载现网图像模型...',
    catalogError: '无法读取网关活跃图像模型列表。',
    retryCatalog: '重试加载',
    noModels: '当前暂无可用的图像生成模型。',
    presetsLabel: '场景模板',
    presets: [
      {
        id: 'product',
        label: '商品主图',
        prompt:
          '磨砂琥珀色精华滴管瓶置于深灰石材桌面，柔和侧逆光勾勒瓶身边缘，干净商业护肤棚拍构图。',
      },
      {
        id: 'portrait',
        label: '人像棚拍',
        prompt:
          '极简棚拍质感肖像，中性色调风衣，柔和主光与边缘轮廓光，自然皮肤纹理，浅景深构图。',
      },
      {
        id: 'edit',
        label: '细节修图',
        prompt:
          '严格保留主体外形与瓶身文字标签，替换为哑光灰摄影台面背景并补充自然底部接触阴影。',
      },
    ],
    promptLabel: '画面描述提示词',
    promptPlaceholder: '描述主体外观、布光方式、景别构图与材质细节',
    promptEmptyError: '请先输入画面描述提示词。',
    referenceTitle: '参考图',
    referencePick: '添加参考图',
    referenceLimit: '最多支持 {max} 张参考图',
    referenceSizeLimit: '单张不超过 {size} MB',
    textOnlyNotice: '当前所选模型仅支持纯文生图，不接收参考图输入。',
    submitLabel: '生成图片',
    signInToGenerate: '登录后生成',
    submittingLabel: '正在生成...',
    statusQueued: '任务已提交排队...',
    statusRunning: '正在生成图片...',
    statusSucceeded: '生成完成',
    statusFailed: '生成失败',
    previewBeforeLabel: '输入参考草图',
    previewAfterLabel: '棚拍生成对比预览',
    previewSliderAria: '拖动对比生成前后效果',
    resultTitle: '效果预览与输出',
    resultEmpty: '配置提示词与模型参数后点击生成图片，直接调用现网接口执行。',
    downloadResult: '下载图片',
    tagResultCta: '去写入 Amazon 合规标记',
    stepsTitle: '三步完成出图',
    steps: [
      {
        title: '选择现网图像模型',
        body: '切换模型后，界面自动按模型契约同步参考图数量上限、支持比例与分辨率档位。',
      },
      {
        title: '填写提示词或上传参考图',
        body: '可纯文本描述生图，也可为支持参考编辑的模型上传商品图或人物参考图。',
      },
      {
        title: '保存结果并继续合规处理',
        body: '生成完成后可直接下载原图，或跳转到人像合规标记工具写入披露元数据。',
      },
    ],
    faqTitle: '常见问题',
    faq: [
      {
        q: '页面直接调用哪些现有接口？',
        a: '从现有定价目录拉取活跃图像模型，纯文生图提交至图像生成接口，携带参考图时上传文件并提交至图像编辑接口，无需新增后端接口。',
      },
      {
        q: '为什么切换不同模型时参数与参考图选项会变化？',
        a: '页面完全依据网关发布的模型契约动态展示选项：纯文生图模型自动隐藏参考图槽位，单一固定参数也不展示冗余下拉。',
      },
      {
        q: '未登录时填写的内容会丢失吗？',
        a: '不会。点击登录后生成会将当前模型、提示词和参数暂存于会话存储，登录返回本页时自动恢复。',
      },
    ],
    related: [
      { label: '全部工具', href: TOOLS_HUB_PATHS['zh-CN'] },
      {
        label: 'Amazon AI 人像合规标记',
        href: STANDALONE_TOOL_PATHS['zh-CN'].complianceTagger,
      },
      { label: '模型定价', href: '/pricing' },
      { label: 'AI 网红工作室', href: '/ai-influencer-studio' },
    ],
  },
  'zh-TW': {
    path: STANDALONE_TOOL_PATHS['zh-TW'].aiImageGenerator,
    title: 'AI 圖片生成器 | OmniMux',
    description:
      '串接 OmniMux 現網圖像生成模型，依模型契約自動控制參考圖數量、比例與解析度，支援登入後直接出圖。',
    h1: 'AI 圖片生成',
    subtitle:
      '直接使用閘道現網活躍圖像模型，依模型契約即時同步參考圖上限、比例與輸出格式。',
    modelLabel: '生成模型',
    modelHint: '僅顯示目前閘道可用的圖像模型。',
    catalogLoading: '正在載入現網圖像模型...',
    catalogError: '無法載入現網圖像模型清單。',
    retryCatalog: '重新載入',
    noModels: '目前沒有可用的圖像生成模型。',
    presetsLabel: '場景範本',
    presets: [
      {
        id: 'product',
        label: '商品主圖',
        prompt:
          '霧面琥珀色精華液滴管瓶置於深灰石材桌面，柔和側逆光勾勒瓶身輪廓，乾淨商業護膚棚拍構圖。',
      },
      {
        id: 'portrait',
        label: '人像棚拍',
        prompt:
          '極簡棚拍質感肖像，中性色調風衣，柔和主光搭配輪廓光，自然膚質與淺景深構圖。',
      },
      {
        id: 'edit',
        label: '細節修圖',
        prompt:
          '嚴格保留主體外觀與標籤文字，將背景替換為霧面灰攝影檯面並補上自然接觸陰影。',
      },
    ],
    promptLabel: '畫面描述提示詞',
    promptPlaceholder: '描述主體外觀、光影與材質構圖細節',
    promptEmptyError: '請先輸入畫面描述提示詞。',
    referenceTitle: '參考圖片',
    referencePick: '加入參考圖片',
    referenceLimit: '最多支援 {max} 張參考圖',
    referenceSizeLimit: '單張上限 {size} MB',
    textOnlyNotice: '此模型僅支援純文生圖，不接收參考圖片上傳。',
    submitLabel: '生成圖片',
    signInToGenerate: '登入後生成',
    submittingLabel: '正在生成...',
    statusQueued: '任務排隊中...',
    statusRunning: '正在生成圖片...',
    statusSucceeded: '生成完成',
    statusFailed: '生成失敗',
    previewBeforeLabel: '輸入參考草圖',
    previewAfterLabel: '棚拍生成預覽',
    previewSliderAria: '拖曳比較生成前後效果',
    resultTitle: '預覽與輸出結果',
    resultEmpty: '設定提示詞與模型參數後點擊生成圖片，直接透過現網閘道執行。',
    downloadResult: '下載圖片',
    tagResultCta: '前往寫入 Amazon 合規標記',
    stepsTitle: '三步驟完成出圖',
    steps: [
      {
        title: '選擇活躍圖像模型',
        body: '切換模型後自動依契約設定參考圖數量上限、支援比例與解析度。',
      },
      {
        title: '撰寫提示詞或加入參考圖',
        body: '支援純文字描述，亦可為支援參考編輯的模型上傳商品與人物圖片。',
      },
      {
        title: '下載並銜接合規標記',
        body: '可將生成成品直接下載，或接續寫入 Amazon 合規中繼資料。',
      },
    ],
    faqTitle: '常見問題',
    faq: [
      {
        q: '未登入前先填好的參數會保留嗎？',
        a: '會的。點擊登入後生成會暫存模型、提示詞與參數，登入返回頁面後自動還原。',
      },
      {
        q: '參考圖片上限如何決定？',
        a: '依據目前選擇的現網模型契約自動調整，純文生圖模型會隱藏上傳區域。',
      },
    ],
    related: [
      { label: '全部工具', href: TOOLS_HUB_PATHS['zh-TW'] },
      {
        label: 'Amazon AI 人像合規標記',
        href: STANDALONE_TOOL_PATHS['zh-TW'].complianceTagger,
      },
      { label: '模型定價', href: '/pricing' },
      { label: 'AI 網紅工作室', href: '/ai-influencer-studio' },
    ],
  },
  ja: {
    path: STANDALONE_TOOL_PATHS.ja.aiImageGenerator,
    title: 'AI 画像生成ツール | OmniMux',
    description:
      '稼働中の画像生成モデルを切り替え、参照画像枚数と比率を契約仕様に合わせて安全に設定できるブラウザ生成ページです。',
    h1: 'AI 画像生成',
    subtitle:
      'ゲートウェイで稼働中の画像モデルを利用し、契約仕様に合わせて参照枚数や比率を自動設定します。',
    modelLabel: '生成モデル',
    modelHint: '現在利用可能な画像モデルのみ表示します。',
    catalogLoading: '利用可能な画像モデルを読み込み中...',
    catalogError: '画像モデル一覧を取得できませんでした。',
    retryCatalog: '再試行',
    noModels: '利用可能な画像モデルがありません。',
    presetsLabel: 'プロンプト例',
    presets: [
      {
        id: 'product',
        label: '商品カット',
        prompt:
          'ダークスレート石材の上に置かれたアンバーガラス製美容液ボトル、柔らかなトップディフューザー光、清潔感のあるスキンケアスタジオ撮影。',
      },
      {
        id: 'portrait',
        label: 'スタジオ人物',
        prompt:
          'ミニマルなニュートラルカラーのトレンチコートを着たスタジオポートレート、指向性キーライト、自然な肌の質感、浅い被写界深度。',
      },
      {
        id: 'edit',
        label: '質感リタッチ',
        prompt:
          '被写体の形状とラベル文字を正確に維持したまま、背景をマットグレーのスタジオ撮影台に置き換え自然な接地影を追加。',
      },
    ],
    promptLabel: 'プロンプト',
    promptPlaceholder: '被写体、照明、構図や質感の詳細を入力してください',
    promptEmptyError: '生成前にプロンプトを入力してください。',
    referenceTitle: '参照画像',
    referencePick: '参照画像を選択',
    referenceLimit: '最大 {max} 枚まで対応',
    referenceSizeLimit: '1ファイル上限 {size} MB',
    textOnlyNotice:
      'このモデルはテキスト生成専用のため、参照画像は使用しません。',
    submitLabel: '画像を生成',
    signInToGenerate: 'ログインして生成',
    submittingLabel: '生成中...',
    statusQueued: 'タスクをキューに登録しました...',
    statusRunning: '画像を生成しています...',
    statusSucceeded: '生成が完了しました',
    statusFailed: '生成に失敗しました',
    previewBeforeLabel: '入力スケッチ・参照',
    previewAfterLabel: '生成スタジオプレビュー',
    previewSliderAria: '生成前後のプレビューを比較',
    resultTitle: 'プレビューと出力結果',
    resultEmpty: 'モデルとプロンプトを設定して画像生成を実行してください。',
    downloadResult: '画像をダウンロード',
    tagResultCta: 'Amazon AI 開示タグを付与',
    stepsTitle: '画像生成の3ステップ',
    steps: [
      {
        title: '稼働中の画像モデルを選択',
        body: 'モデルの契約仕様に合わせてアスペクト比や解像度、参照枚数の上限が切り替わります。',
      },
      {
        title: 'プロンプトと任意の参照画像を設定',
        body: 'テキストのみでの生成に加え、対応モデルでは商品や人物の参照画像を添付できます。',
      },
      {
        title: '結果を確認してダウンロード',
        body: '生成した画像を保存したり、Amazon AI 人物開示タグツールへそのまま進めます。',
      },
    ],
    faqTitle: 'よくある質問',
    faq: [
      {
        q: '未ログイン状態で入力したプロンプトは保存されますか？',
        a: 'はい。ログインして生成を押すとモデルと入力内容を一時保存し、ログイン後に自動復元します。',
      },
      {
        q: 'モデルごとに表示される項目が異なるのはなぜですか？',
        a: '各モデルが公開する契約仕様に基づき、対応している比率・解像度・参照枚数のみを表示しているためです。',
      },
    ],
    related: [
      { label: 'すべてのツール', href: TOOLS_HUB_PATHS.ja },
      {
        label: 'Amazon AI 人物開示タグ',
        href: STANDALONE_TOOL_PATHS.ja.complianceTagger,
      },
      { label: '料金', href: '/pricing' },
      { label: 'AI インフルエンサースタジオ', href: '/ai-influencer-studio' },
    ],
  },
  es: {
    path: STANDALONE_TOOL_PATHS.es.aiImageGenerator,
    title: 'Generador de Imágenes IA | OmniMux',
    description:
      'Crea y edita imágenes comerciales con modelos activos en OmniMux y límites automáticos de referencias y formato.',
    h1: 'Generador de Imágenes IA',
    subtitle:
      'Accede a los modelos de imagen activos del gateway con límites automáticos de referencias, proporciones y formato.',
    modelLabel: 'Modelo de generación',
    modelHint: 'Solo se muestran modelos de imagen activos en el gateway.',
    catalogLoading: 'Cargando modelos activos...',
    catalogError: 'No se pudo cargar el catálogo de modelos de imagen.',
    retryCatalog: 'Reintentar',
    noModels: 'No hay modelos de imagen activos disponibles en este momento.',
    presetsLabel: 'Plantillas de prompt',
    presets: [
      {
        id: 'product',
        label: 'Foto de producto',
        prompt:
          'Frasco cuentagotas ámbar esmerilado sobre piedra oscura mate, iluminación lateral suave, composición comercial de cuidado de la piel.',
      },
      {
        id: 'portrait',
        label: 'Retrato editorial',
        prompt:
          'Retrato de estudio con gabardina neutra minimalista, luz principal direccional, textura natural de piel y fondo suave.',
      },
      {
        id: 'edit',
        label: 'Retoque de fondo',
        prompt:
          'Conserva la forma del producto y el texto de la etiqueta mientras reemplazas el fondo por una superficie gris mate de estudio con sombra natural.',
      },
    ],
    promptLabel: 'Prompt de imagen',
    promptPlaceholder: 'Describe el sujeto, iluminación, encuadre y materiales',
    promptEmptyError: 'Escribe un prompt antes de generar.',
    referenceTitle: 'Imágenes de referencia',
    referencePick: 'Añadir referencias',
    referenceLimit: 'Hasta {max} imágenes permitidas',
    referenceSizeLimit: 'Máximo {size} MB por archivo',
    textOnlyNotice:
      'Este modelo solo admite texto a imagen y no acepta imágenes de referencia.',
    submitLabel: 'Generar imagen',
    signInToGenerate: 'Inicia sesión para generar',
    submittingLabel: 'Generando...',
    statusQueued: 'Tarea en cola en el gateway...',
    statusRunning: 'Generando imagen...',
    statusSucceeded: 'Generación completada',
    statusFailed: 'Error en la generación',
    previewBeforeLabel: 'Boceto o referencia',
    previewAfterLabel: 'Vista de estudio renderizada',
    previewSliderAria: 'Comparar vista previa antes y después',
    resultTitle: 'Vista previa y salida',
    resultEmpty:
      'Configura los parámetros del modelo y pulsa Generar imagen para ejecutar en vivo.',
    downloadResult: 'Descargar imagen',
    tagResultCta: 'Etiquetar cumplimiento Amazon AI',
    stepsTitle: 'Tres pasos para generar',
    steps: [
      {
        title: 'Elige un modelo activo',
        body: 'Las proporciones, resoluciones y límites de referencia se ajustan automáticamente al contrato del modelo.',
      },
      {
        title: 'Redacta el prompt y añade referencias',
        body: 'Genera desde texto o sube imágenes de referencia si el modelo elegido admite edición.',
      },
      {
        title: 'Descarga y continúa el flujo',
        body: 'Guarda la imagen generada o aplica metadatos locales de cumplimiento Amazon AI.',
      },
    ],
    faqTitle: 'Preguntas frecuentes',
    faq: [
      {
        q: '¿Se conservan los parámetros al iniciar sesión?',
        a: 'Sí. El modelo, prompt y opciones seleccionados se guardan temporalmente en el navegador y se restauran al volver.',
      },
      {
        q: '¿Por qué cambian los controles según el modelo?',
        a: 'Cada modelo declara sus proporciones, formatos y cupo de referencias en el catálogo del gateway.',
      },
    ],
    related: [
      { label: 'Todas las herramientas', href: TOOLS_HUB_PATHS.es },
      {
        label: 'Etiquetador IA Amazon',
        href: STANDALONE_TOOL_PATHS.es.complianceTagger,
      },
      { label: 'Precios', href: '/pricing' },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
    ],
  },
  id: {
    path: STANDALONE_TOOL_PATHS.id.aiImageGenerator,
    title: 'Generator Gambar AI | OmniMux',
    description:
      'Buat dan edit gambar produk dengan model aktif OmniMux serta batas referensi, rasio, dan resolusi sesuai kontrak model.',
    h1: 'Generator Gambar AI',
    subtitle:
      'Gunakan model gambar aktif di gateway dengan penyesuaian otomatis jumlah referensi, rasio aspek, dan format output.',
    modelLabel: 'Model generasi',
    modelHint: 'Hanya menampilkan model gambar yang aktif di gateway.',
    catalogLoading: 'Memuat daftar model gambar...',
    catalogError: 'Gagal memuat model gambar aktif dari gateway.',
    retryCatalog: 'Coba lagi',
    noModels: 'Belum ada model gambar aktif yang tersedia saat ini.',
    presetsLabel: 'Contoh prompt',
    presets: [
      {
        id: 'product',
        label: 'Foto produk',
        prompt:
          'Botol serum kaca amber buram di atas batu gelap, pencahayaan tepi lembut, komposisi fotografi produk skincare studio.',
      },
      {
        id: 'portrait',
        label: 'Potret studio',
        prompt:
          'Potret studio editorial mengenakan mantel netral minimalis, cahaya utama terarah, tekstur kulit alami, depth of field dangkal.',
      },
      {
        id: 'edit',
        label: 'Perbaikan latar',
        prompt:
          'Pertahankan bentuk produk dan teks label secara akurat sembari mengganti latar menjadi permukaan studio abu matte dengan bayangan natural.',
      },
    ],
    promptLabel: 'Prompt deskripsi',
    promptPlaceholder:
      'Jelaskan objek, pencahayaan, sudut kamera, dan detail tekstur',
    promptEmptyError: 'Masukkan prompt terlebih dahulu sebelum membuat gambar.',
    referenceTitle: 'Gambar referensi',
    referencePick: 'Pilih gambar referensi',
    referenceLimit: 'Maksimal {max} gambar referensi',
    referenceSizeLimit: 'Maksimal {size} MB per file',
    textOnlyNotice:
      'Model ini hanya mendukung teks ke gambar tanpa slot referensi.',
    submitLabel: 'Buat gambar',
    signInToGenerate: 'Masuk untuk membuat',
    submittingLabel: 'Sedang memproses...',
    statusQueued: 'Tugas masuk antrean gateway...',
    statusRunning: 'Sedang membuat gambar...',
    statusSucceeded: 'Pembuatan gambar selesai',
    statusFailed: 'Pembuatan gambar gagal',
    previewBeforeLabel: 'Sketsa atau referensi awal',
    previewAfterLabel: 'Pratinjau hasil studio',
    previewSliderAria: 'Bandingkan pratinjau sebelum dan sesudah',
    resultTitle: 'Pratinjau & hasil',
    resultEmpty:
      'Atur parameter model lalu tekan Buat gambar untuk memproses melalui gateway.',
    downloadResult: 'Unduh gambar',
    tagResultCta: 'Tambah Tag Kepatuhan AI Amazon',
    stepsTitle: 'Tiga langkah pembuatan gambar',
    steps: [
      {
        title: 'Pilih model gambar aktif',
        body: 'Rasio, resolusi, format file, serta batas unggah referensi menyesuaikan kontrak model secara otomatis.',
      },
      {
        title: 'Tulis prompt dan tambah referensi opsional',
        body: 'Gunakan deskripsi teks saja atau unggah gambar referensi pada model yang mendukung penyuntingan.',
      },
      {
        title: 'Unduh atau beri tag kepatuhan',
        body: 'Simpan hasil gambar atau lanjutkan ke penanda kepatuhan AI Amazon di browser.',
      },
    ],
    faqTitle: 'Pertanyaan umum',
    faq: [
      {
        q: 'Apakah isian saya tersimpan saat diminta masuk akun?',
        a: 'Ya. Pilihan model, prompt, dan parameter disimpan sementara di browser dan dipulihkan otomatis setelah masuk.',
      },
      {
        q: 'Mengapa opsi unggah referensi berbeda tiap model?',
        a: 'Setiap model mengikuti batas masukan yang dinyatakan dalam kontrak gateway.',
      },
    ],
    related: [
      { label: 'Semua alat', href: TOOLS_HUB_PATHS.id },
      {
        label: 'Penanda Kepatuhan AI Amazon',
        href: STANDALONE_TOOL_PATHS.id.complianceTagger,
      },
      { label: 'Harga model', href: '/pricing' },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
    ],
  },
}
