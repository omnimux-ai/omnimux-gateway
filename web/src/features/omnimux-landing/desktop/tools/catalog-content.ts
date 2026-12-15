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

import {
  STANDALONE_TOOL_PATHS,
  TOOLS_HUB_PATHS,
  type StandaloneToolKind,
} from './catalog-paths'
import { TOOL_PATHS, type ToolLocale, type ToolPageContent } from './paths'

export type HubCategory = 'all' | 'creative' | 'video'

export interface HubToolCardCopy {
  id: 'video' | 'photo' | 'transcript' | 'complianceTagger'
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
      { key: 'creative', label: 'Compliance & Creative' },
      { key: 'video', label: 'Media Parsing' },
    ],
    tools: [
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
      { key: 'creative', label: '创意合规' },
      { key: 'video', label: '视频解析' },
    ],
    tools: [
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
      { key: 'creative', label: '創意合規' },
      { key: 'video', label: '影片解析' },
    ],
    tools: [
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
      { key: 'creative', label: 'クリエイティブ・規約' },
      { key: 'video', label: 'メディア解析' },
    ],
    tools: [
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
      { key: 'creative', label: 'Cumplimiento y diseño' },
      { key: 'video', label: 'Análisis multimedia' },
    ],
    tools: [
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
      { key: 'creative', label: 'Kepatuhan & Kreatif' },
      { key: 'video', label: 'Analisis Media' },
    ],
    tools: [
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
  Record<StandaloneToolKind, ComplianceTaggerPageContent>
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
