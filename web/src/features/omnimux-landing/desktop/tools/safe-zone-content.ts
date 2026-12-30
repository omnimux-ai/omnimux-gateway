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
// fork: localized copy for the browser-local TikTok Safe Zone Checker tool.
// Kept free of React/JSX and '@/...' aliases so rsbuild.config.ts and
// site-metadata consume exact localized text without cycles.

import { STANDALONE_TOOL_PATHS, TOOLS_HUB_PATHS } from './catalog-paths'
import type { SafeZonePresetId } from './lib/safe-zone'
import { TOOL_PATHS, type ToolLocale, type ToolPageContent } from './paths'

export interface SafeZonePageContent extends ToolPageContent {
  fitAria: string
  fitCover: string
  fitContain: string
  playVideo: string
  pauseVideo: string
  uploadAria: string
  presetLabel: string
  presetNames: Record<SafeZonePresetId, string>
  metricTop: string
  metricBottom: string
  metricLeft: string
  metricRight: string
  metricSafe: string
  toggleZone: string
  toggleUi: string
  opacityLabel: string
  uploadBtn: string
  resetBtn: string
  uploadHint: string
  downloadTemplate: string
  downloadPreview: string
  bridgeTitle: string
  bridgeBody: string
  bridgePrimary: string
  bridgeSecondary: string
  tableTitle: string
  thPreset: string
  errUnsupportedType: string
  toastTemplateDone: string
  toastPreviewDone: string
  toastExportFailed: string
}

export const SAFE_ZONE_PAGES: Record<ToolLocale, SafeZonePageContent> = {
  en: {
    path: STANDALONE_TOOL_PATHS.en.safeZone,
    title: 'TikTok Safe Zone Checker & 1080x1920 Template | OmniMux',
    description:
      'Preview 9:16 video or image framing against TikTok, Reels, and Shorts overlays and export a transparent 1080×1920 PNG safe zone template locally.',
    h1: 'TikTok Safe Zone Checker',
    subtitle:
      'Check 9:16 framing against platform overlays and export a 1080×1920 PNG template locally',
    fitAria: 'Preview fit',
    fitCover: 'Cover',
    fitContain: 'Contain',
    playVideo: 'Play',
    pauseVideo: 'Pause',
    uploadAria: 'Upload image or video',
    presetLabel: 'Platform preset',
    presetNames: {
      'tiktok-organic': 'TikTok Organic',
      'tiktok-ads': 'TikTok Ads & Shop',
      reels: 'Instagram Reels',
      shorts: 'YouTube Shorts',
      universal: 'All 3 Platforms',
    },
    metricTop: 'Top',
    metricBottom: 'Bottom',
    metricLeft: 'Left',
    metricRight: 'Right',
    metricSafe: 'Safe core',
    toggleZone: 'Safe zone',
    toggleUi: 'Platform UI',
    opacityLabel: 'Overlay opacity',
    uploadBtn: 'Upload image or video',
    resetBtn: 'Reset',
    uploadHint: 'MP4, MOV, WebM, PNG, JPG or WebP, processed locally',
    downloadTemplate: 'Download 1080×1920 PNG Template',
    downloadPreview: 'Download Preview',
    bridgeTitle: 'Generate ad-ready 9:16 video safely',
    bridgeBody:
      'Create product videos framed for mobile feeds in AI Influencer Studio, then stamp required disclosure metadata before publishing.',
    bridgePrimary: 'AI Influencer Studio',
    bridgeSecondary: 'Compliance Tagger',
    tableTitle: '1080×1920 safe zone pixel reference',
    thPreset: 'Preset',
    errUnsupportedType:
      'Unsupported file type. Use MP4, MOV, WebM, PNG, JPG or WebP.',
    toastTemplateDone: 'Transparent 1080×1920 PNG downloaded',
    toastPreviewDone: 'Preview PNG downloaded',
    toastExportFailed: 'Could not export PNG. Try again in another browser.',
    stepsTitle: 'Three steps to clean 9:16 framing',
    steps: [
      {
        title: 'Pick a platform preset',
        body: 'Select TikTok Organic, TikTok Ads & Shop, Reels, Shorts or the cross-platform universal box.',
      },
      {
        title: 'Drop your image or video',
        body: 'Inspect headlines, hooks, faces and captions against real overlay coordinates in your browser.',
      },
      {
        title: 'Export the PNG overlay',
        body: 'Download a transparent 1080×1920 guide layer for CapCut, Premiere Pro, DaVinci or Figma.',
      },
    ],
    faqTitle: 'FAQ',
    faq: [
      {
        q: 'Are my videos or images uploaded to a server?',
        a: 'No. Preview decoding and PNG template generation run completely inside your browser memory without uploading media.',
      },
      {
        q: 'What is the difference between TikTok Organic and Ads & Shop?',
        a: 'Organic posts need roughly 420 px clearance at the bottom, while paid ads and Shop anchors expand the lower overlay to 660 px.',
      },
      {
        q: 'Which preset works for cross-posting across TikTok, Reels and Shorts?',
        a: 'Use All 3 Platforms (768×960 px safe core) to clear the strictest top, bottom, left and right overlays at once.',
      },
      {
        q: 'How do I use the transparent PNG template in CapCut or Premiere?',
        a: 'Place the downloaded 1080×1920 PNG on the top track while aligning hooks and captions, then hide or delete the track before final export.',
      },
      {
        q: 'Are safe zone dimensions fixed on every phone model?',
        a: 'No. Exact overlays shift slightly with caption line count and device aspect ratio, so keeping a modest inner margin prevents edge clips.',
      },
    ],
    related: [
      { label: 'TikTok Video Downloader', href: TOOL_PATHS.en.video },
      { label: 'TikTok Photo Downloader', href: TOOL_PATHS.en.photo },
      { label: 'TikTok Transcript Generator', href: TOOL_PATHS.en.transcript },
      {
        label: 'TikTok Profile Picture Downloader',
        href: TOOL_PATHS.en.avatar,
      },
      {
        label: 'Amazon AI Compliance Tagger',
        href: STANDALONE_TOOL_PATHS.en.complianceTagger,
      },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
      { label: 'All Tools', href: TOOLS_HUB_PATHS.en },
    ],
  },
  'zh-CN': {
    path: STANDALONE_TOOL_PATHS['zh-CN'].safeZone,
    title: 'TikTok 安全区检测 — 9:16 参考 | OmniMux',
    description:
      '在浏览器本地预览 9:16 视频或图片在 TikTok、Reels 与 Shorts 中的界面遮挡区域，并一键导出 1080×1920 透明 PNG 参考模板。',
    h1: 'TikTok 安全区检测',
    subtitle: '本地检查 9:16 画面遮挡区域，一键导出 1080×1920 透明参考模板',
    fitAria: '画面适配方式',
    fitCover: '铺满',
    fitContain: '完整',
    playVideo: '播放',
    pauseVideo: '暂停',
    uploadAria: '上传图片或视频',
    presetLabel: '平台预设',
    presetNames: {
      'tiktok-organic': 'TikTok 自然流',
      'tiktok-ads': 'TikTok 广告与挂车',
      reels: 'Instagram Reels',
      shorts: 'YouTube Shorts',
      universal: '三平台通用',
    },
    metricTop: '顶部',
    metricBottom: '底部',
    metricLeft: '左侧',
    metricRight: '右侧',
    metricSafe: '核心安全区',
    toggleZone: '安全区遮罩',
    toggleUi: '模拟界面',
    opacityLabel: '遮罩透明度',
    uploadBtn: '上传图片或视频',
    resetBtn: '重置',
    uploadHint: '支持 MP4、MOV、WebM、PNG、JPG 或 WebP，仅在本地处理',
    downloadTemplate: '下载 1080×1920 透明模板',
    downloadPreview: '下载合成预览图',
    bridgeTitle: '在 AI 网红工作室生成视频',
    bridgeBody:
      '在 AI 网红工作室生成适配手机信息流的产品视频，发布前再写入合规标注信息。',
    bridgePrimary: 'AI 网红工作室',
    bridgeSecondary: '合规标记工具',
    tableTitle: '1080×1920 安全区对照表',
    thPreset: '预设档位',
    errUnsupportedType:
      '暂不支持该文件格式，请选择 MP4、MOV、WebM、PNG、JPG 或 WebP。',
    toastTemplateDone: '已导出透明 1080×1920 PNG 模板',
    toastPreviewDone: '已导出合成预览图',
    toastExportFailed: '导出 PNG 失败，请更换浏览器重试。',
    stepsTitle: '三步检查 9:16 安全区',
    steps: [
      {
        title: '选择平台',
        body: '切换 TikTok 自然流、广告与挂车、Reels、Shorts 或三平台通用框。',
      },
      {
        title: '拖入图片或视频',
        body: '在浏览器本地对照标题、钩子文案、人物面部与字幕位置是否被遮挡。',
      },
      {
        title: '下载参考图',
        body: '导出 1080×1920 透明 PNG 叠加在剪映、Premiere、达芬奇或 Figma 顶层参考。',
      },
    ],
    faqTitle: '常见问题',
    faq: [
      {
        q: '我的视频或图片会上传到服务器吗？',
        a: '不会。素材解码、实时叠加预览与 PNG 模板生成全部在你的浏览器本地完成，不会上传任何文件。',
      },
      {
        q: 'TikTok 自然流与广告挂车的安全区有什么区别？',
        a: '自然流底部约需预留 420 px，而带广告标识、行动按钮或挂车组件的视频底部遮挡区扩大至约 660 px。',
      },
      {
        q: '同时分发 TikTok、Reels 和 Shorts 选哪一档？',
        a: '选择三平台通用预设（核心安全区 768×960 px），一次兼顾三个平台最严格的上下左右边距。',
      },
      {
        q: '透明 PNG 模板怎么放到剪映或 Premiere 里用？',
        a: '将导出的 1080×1920 PNG 放在时间轴最顶层用于对齐标题与字幕，最终成片导出前隐藏或删除该轨道即可。',
      },
      {
        q: '不同手机机型上的遮挡区域完全一样吗？',
        a: '会有细微差异，文案行数和屏幕比例变化会影响边缘位置，关键文字建议再往安全区内部留出少许缓冲。',
      },
    ],
    related: [
      { label: 'TikTok 视频下载', href: TOOL_PATHS['zh-CN'].video },
      { label: 'TikTok 图文下载', href: TOOL_PATHS['zh-CN'].photo },
      { label: 'TikTok 字幕提取', href: TOOL_PATHS['zh-CN'].transcript },
      { label: 'TikTok 头像下载', href: TOOL_PATHS['zh-CN'].avatar },
      {
        label: 'Amazon AI 合规标记',
        href: STANDALONE_TOOL_PATHS['zh-CN'].complianceTagger,
      },
      { label: 'AI 网红工作室', href: '/ai-influencer-studio' },
      { label: '全部工具', href: TOOLS_HUB_PATHS['zh-CN'] },
    ],
  },
  'zh-TW': {
    path: STANDALONE_TOOL_PATHS['zh-TW'].safeZone,
    title: 'TikTok 安全區檢測 — 9:16 透明模板 | OmniMux',
    description:
      '在瀏覽器本地預覽 9:16 影片或圖片於 TikTok、Reels 與 Shorts 的介面遮擋範圍，一鍵匯出 1080×1920 透明 PNG 參考模板。',
    h1: 'TikTok 安全區檢測',
    subtitle: '本地檢查 9:16 畫面遮擋區域，一鍵匯出 1080×1920 透明參考模板',
    fitAria: '畫面縮放方式',
    fitCover: '填滿',
    fitContain: '完整',
    playVideo: '播放',
    pauseVideo: '暫停',
    uploadAria: '上傳圖片或影片',
    presetLabel: '平台預設',
    presetNames: {
      'tiktok-organic': 'TikTok 自然流量',
      'tiktok-ads': 'TikTok 廣告與購物',
      reels: 'Instagram Reels',
      shorts: 'YouTube Shorts',
      universal: '三平台通用',
    },
    metricTop: '頂部',
    metricBottom: '底部',
    metricLeft: '左側',
    metricRight: '右側',
    metricSafe: '核心安全區',
    toggleZone: '安全區遮罩',
    toggleUi: '模擬介面',
    opacityLabel: '遮罩透明度',
    uploadBtn: '上傳圖片或影片',
    resetBtn: '重設',
    uploadHint: '支援 MP4、MOV、WebM、PNG、JPG 或 WebP，僅在本地處理',
    downloadTemplate: '下載 1080×1920 透明模板',
    downloadPreview: '下載合成預覽圖',
    bridgeTitle: '按安全區製作可投放的直式影片',
    bridgeBody:
      '在 AI 網紅工作室生成適配手機動態牆的商品影片，發佈前再寫入合規標記資訊。',
    bridgePrimary: 'AI 網紅工作室',
    bridgeSecondary: '合規標記工具',
    tableTitle: '1080×1920 安全區像素對照表',
    thPreset: '預設檔位',
    errUnsupportedType:
      '暫不支援此檔案格式，請選擇 MP4、MOV、WebM、PNG、JPG 或 WebP。',
    toastTemplateDone: '已匯出透明 1080×1920 PNG 模板',
    toastPreviewDone: '已匯出合成預覽圖',
    toastExportFailed: '匯出 PNG 失敗，請更換瀏覽器重試。',
    stepsTitle: '三步檢查 9:16 構圖安全區',
    steps: [
      {
        title: '選擇目標平台',
        body: '切換 TikTok 自然流量、廣告與購物、Reels、Shorts 或三平台通用框。',
      },
      {
        title: '拖入圖片或影片',
        body: '在瀏覽器本地對照標題、開場鉤子、人物臉部與字幕是否會被介面遮住。',
      },
      {
        title: '匯出透明參考圖',
        body: '下載 1080×1920 透明 PNG 放在剪映、Premiere、DaVinci Resolve 或 Figma 最上層對齊。',
      },
    ],
    faqTitle: '常見問題',
    faq: [
      {
        q: '影片或圖片會上傳到伺服器嗎？',
        a: '不會。素材解碼、即時疊加預覽與 PNG 模板產生全部在你的瀏覽器本地完成，不會上傳任何檔案。',
      },
      {
        q: 'TikTok 自然流量與廣告購物的安全區有何差異？',
        a: '自然流量底部約需預留 420 px，而含有廣告標示、行動按鈕或購物連結的影片底部遮擋區擴大至約 660 px。',
      },
      {
        q: '同時發佈至 TikTok、Reels 和 Shorts 該選哪一檔？',
        a: '選擇三平台通用預設（核心安全區 768×960 px），一次兼顧三個平台最嚴格的上下左右邊距。',
      },
      {
        q: '如何在剪映或 Premiere 中使用透明 PNG 模板？',
        a: '將下載的 1080×1920 PNG 放在時間軸最頂層以對齊標題與字幕，最終匯出成片前隱藏或移除該軌道即可。',
      },
      {
        q: '每款手機的遮擋區域完全相同嗎？',
        a: '會有細微差異，文案行數與螢幕比例會影響邊緣位置，建議關鍵文字再往安全區內側保留緩衝。',
      },
    ],
    related: [
      { label: 'TikTok 影片下載', href: TOOL_PATHS['zh-TW'].video },
      { label: 'TikTok 圖文下載', href: TOOL_PATHS['zh-TW'].photo },
      { label: 'TikTok 字幕提取', href: TOOL_PATHS['zh-TW'].transcript },
      { label: 'TikTok 高畫質頭像下載', href: TOOL_PATHS['zh-TW'].avatar },
      {
        label: 'Amazon AI 合規標記',
        href: STANDALONE_TOOL_PATHS['zh-TW'].complianceTagger,
      },
      { label: 'AI 網紅工作室', href: '/ai-influencer-studio' },
      { label: '全部工具', href: TOOLS_HUB_PATHS['zh-TW'] },
    ],
  },
  ja: {
    path: STANDALONE_TOOL_PATHS.ja.safeZone,
    title: 'TikTok セーフゾーン確認ツール 9:16 | OmniMux',
    description:
      '9:16 動画や画像を TikTok・Reels・Shorts の UI 重なりと照合し、透過 1080×1920 PNG テンプレートをブラウザ内で書き出します。',
    h1: 'TikTok セーフゾーン確認',
    subtitle:
      '9:16 の構図とプラットフォーム UI の重なりをローカルで確認し、1080×1920 透過 PNG を書き出し',
    fitAria: 'プレビュー表示方法',
    fitCover: '全面表示',
    fitContain: '全体表示',
    playVideo: '再生',
    pauseVideo: '一時停止',
    uploadAria: '画像または動画をアップロード',
    presetLabel: 'プラットフォーム',
    presetNames: {
      'tiktok-organic': 'TikTok 通常投稿',
      'tiktok-ads': 'TikTok 広告・ショップ',
      reels: 'Instagram Reels',
      shorts: 'YouTube Shorts',
      universal: '3プラットフォーム共通',
    },
    metricTop: '上余白',
    metricBottom: '下余白',
    metricLeft: '左余白',
    metricRight: '右余白',
    metricSafe: '安全エリア',
    toggleZone: 'ガイド表示',
    toggleUi: 'UI プレビュー',
    opacityLabel: '不透明度',
    uploadBtn: '画像・動画を選択',
    resetBtn: 'リセット',
    uploadHint: 'MP4・MOV・WebM・PNG・JPG・WebP 対応（端末内処理）',
    downloadTemplate: '1080×1920 透過 PNG を保存',
    downloadPreview: 'プレビュー画像を保存',
    bridgeTitle: '安全エリアに収まる縦型動画を生成',
    bridgeBody:
      'AI インフルエンサースタジオで商品動画を作成し、投稿前に開示タグをローカル付与できます。',
    bridgePrimary: 'AI インフルエンサースタジオ',
    bridgeSecondary: 'AI 開示タグツール',
    tableTitle: '1080×1920 セーフゾーン基準表',
    thPreset: 'プリセット',
    errUnsupportedType:
      '非対応の形式です。MP4・MOV・WebM・PNG・JPG・WebP を選択してください。',
    toastTemplateDone: '透過 1080×1920 PNG を保存しました',
    toastPreviewDone: 'プレビュー PNG を保存しました',
    toastExportFailed:
      'PNG の書き出しに失敗しました。別のブラウザでお試しください。',
    stepsTitle: '3ステップで 9:16 構図を確認',
    steps: [
      {
        title: 'プラットフォームを選ぶ',
        body: 'TikTok 通常投稿・広告とショップ・Reels・Shorts・3プラットフォーム共通から切り替えます。',
      },
      {
        title: '素材をドロップする',
        body: '見出し・フック・顔・テロップが UI と重ならないかブラウザ内で確認します。',
      },
      {
        title: '透過 PNG を書き出す',
        body: '1080×1920 透過レイヤーを CapCut・Premiere・DaVinci・Figma の最上位トラックに配置します。',
      },
    ],
    faqTitle: 'よくある質問',
    faq: [
      {
        q: '動画や画像はサーバーに送信されますか？',
        a: 'いいえ。デコード・重ね合わせ表示・PNG 書き出しはすべてブラウザ内のメモリで完結し、外部へ送信されません。',
      },
      {
        q: 'TikTok 通常投稿と広告・ショップの違いは何ですか？',
        a: '通常投稿の下余白は約 420 px ですが、広告ラベルやショップボタンが出る投稿は約 660 px まで拡大します。',
      },
      {
        q: 'TikTok・Reels・Shorts に同時投稿するならどれを選ぶべきですか？',
        a: '「3プラットフォーム共通」（768×960 px）を使えば、全媒体で最も厳しい上下左右の余白をまとめて確保できます。',
      },
      {
        q: '透過 PNG テンプレートは CapCut や Premiere でどう使いますか？',
        a: 'ダウンロードした 1080×1920 PNG を最上位トラックに置いて位置合わせし、書き出し前に非表示または削除します。',
      },
      {
        q: 'セーフゾーンの寸法は全機種で完全に同じですか？',
        a: 'キャプションの行数や画面比率によりわずかに変動するため、安全エリアの内側に少し余裕を残すのが安全です。',
      },
    ],
    related: [
      { label: 'TikTok 動画保存', href: TOOL_PATHS.ja.video },
      { label: 'TikTok 画像保存', href: TOOL_PATHS.ja.photo },
      { label: 'TikTok 字幕抽出', href: TOOL_PATHS.ja.transcript },
      { label: 'TikTok 高画質アイコン保存', href: TOOL_PATHS.ja.avatar },
      {
        label: 'Amazon AI 人物開示タグ',
        href: STANDALONE_TOOL_PATHS.ja.complianceTagger,
      },
      { label: 'AI インフルエンサースタジオ', href: '/ai-influencer-studio' },
      { label: 'すべてのツール', href: TOOLS_HUB_PATHS.ja },
    ],
  },
  es: {
    path: STANDALONE_TOOL_PATHS.es.safeZone,
    title: 'Comprobador de Zona Segura TikTok 9:16 | OmniMux',
    description:
      'Comprueba vídeos e imágenes 9:16 frente a las capas de TikTok, Reels y Shorts y exporta una plantilla PNG transparente 1080×1920 en tu navegador.',
    h1: 'Comprobador de zona segura TikTok',
    subtitle:
      'Revisa el encuadre 9:16 frente a la interfaz de cada red y exporta una plantilla PNG 1080×1920 en local',
    fitAria: 'Ajuste de vista previa',
    fitCover: 'Cubrir',
    fitContain: 'Contener',
    playVideo: 'Reproducir',
    pauseVideo: 'Pausar',
    uploadAria: 'Subir imagen o vídeo',
    presetLabel: 'Plataforma',
    presetNames: {
      'tiktok-organic': 'TikTok orgánico',
      'tiktok-ads': 'TikTok Ads y Shop',
      reels: 'Instagram Reels',
      shorts: 'YouTube Shorts',
      universal: '3 plataformas',
    },
    metricTop: 'Arriba',
    metricBottom: 'Abajo',
    metricLeft: 'Izquierda',
    metricRight: 'Derecha',
    metricSafe: 'Área segura',
    toggleZone: 'Zona segura',
    toggleUi: 'Interfaz',
    opacityLabel: 'Opacidad',
    uploadBtn: 'Elegir imagen o vídeo',
    resetBtn: 'Restablecer',
    uploadHint: 'MP4, MOV, WebM, PNG, JPG o WebP, procesado en local',
    downloadTemplate: 'Descargar PNG 1080×1920 transparente',
    downloadPreview: 'Descargar vista previa',
    bridgeTitle: 'Crea vídeos 9:16 listos para anuncios',
    bridgeBody:
      'Genera vídeos de producto adaptados al feed móvil en AI Influencer Studio y añade metadatos de cumplimiento antes de publicar.',
    bridgePrimary: 'AI Influencer Studio',
    bridgeSecondary: 'Etiquetador IA',
    tableTitle: 'Referencia de píxeles 1080×1920',
    thPreset: 'Ajuste',
    errUnsupportedType:
      'Formato no compatible. Usa MP4, MOV, WebM, PNG, JPG o WebP.',
    toastTemplateDone: 'Plantilla PNG 1080×1920 transparente descargada',
    toastPreviewDone: 'Vista previa PNG descargada',
    toastExportFailed: 'No se pudo exportar el PNG. Prueba con otro navegador.',
    stepsTitle: 'Tres pasos para encuadrar en 9:16',
    steps: [
      {
        title: 'Elige una plataforma',
        body: 'Selecciona TikTok orgánico, Ads y Shop, Reels, Shorts o la caja común de 3 plataformas.',
      },
      {
        title: 'Carga tu imagen o vídeo',
        body: 'Revisa titulares, ganchos, rostros y subtítulos frente a las coordenadas reales en el navegador.',
      },
      {
        title: 'Exporta la capa PNG',
        body: 'Descarga una guía transparente 1080×1920 para CapCut, Premiere Pro, DaVinci o Figma.',
      },
    ],
    faqTitle: 'Preguntas frecuentes',
    faq: [
      {
        q: '¿Se suben mis vídeos o imágenes a algún servidor?',
        a: 'No. La decodificación de vista previa y la exportación del PNG ocurren por completo en la memoria de tu navegador.',
      },
      {
        q: '¿Qué diferencia hay entre TikTok orgánico y Ads y Shop?',
        a: 'En publicaciones orgánicas conviene dejar unos 420 px abajo; en anuncios y enlaces de Shop el bloque inferior sube a 660 px.',
      },
      {
        q: '¿Qué ajuste sirve para publicar en TikTok, Reels y Shorts a la vez?',
        a: 'Usa 3 plataformas (núcleo seguro de 768×960 px) para respetar a la vez los márgenes más estrictos.',
      },
      {
        q: '¿Cómo uso el PNG transparente en CapCut o Premiere?',
        a: 'Coloca el archivo 1080×1920 en la pista superior para alinear textos y subtítulos, y ocúltalo o bórralo antes de exportar.',
      },
      {
        q: '¿Las zonas seguras son idénticas en todos los teléfonos?',
        a: 'Varían ligeramente según la proporción de pantalla y las líneas del texto; deja un margen interior extra para evitar cortes.',
      },
    ],
    related: [
      { label: 'Descargador de vídeos TikTok', href: TOOL_PATHS.es.video },
      { label: 'Descargador de fotos TikTok', href: TOOL_PATHS.es.photo },
      {
        label: 'Extractor de subtítulos TikTok',
        href: TOOL_PATHS.es.transcript,
      },
      { label: 'Foto de perfil de TikTok HD', href: TOOL_PATHS.es.avatar },
      {
        label: 'Etiquetador IA Amazon',
        href: STANDALONE_TOOL_PATHS.es.complianceTagger,
      },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
      { label: 'Todas las herramientas', href: TOOLS_HUB_PATHS.es },
    ],
  },
  id: {
    path: STANDALONE_TOOL_PATHS.id.safeZone,
    title: 'Cek Zona Aman TikTok & Template 9:16 | OmniMux',
    description:
      'Pratinjau video atau gambar 9:16 terhadap overlay TikTok, Reels, dan Shorts lalu ekspor template PNG transparan 1080×1920 langsung di browser.',
    h1: 'Cek Zona Aman TikTok',
    subtitle:
      'Periksa tata letak 9:16 terhadap overlay platform dan ekspor template PNG 1080×1920 secara lokal',
    fitAria: 'Mode pratinjau',
    fitCover: 'Penuh',
    fitContain: 'Utuh',
    playVideo: 'Putar',
    pauseVideo: 'Jeda',
    uploadAria: 'Unggah gambar atau video',
    presetLabel: 'Preset platform',
    presetNames: {
      'tiktok-organic': 'TikTok Organik',
      'tiktok-ads': 'TikTok Ads & Shop',
      reels: 'Instagram Reels',
      shorts: 'YouTube Shorts',
      universal: '3 Platform',
    },
    metricTop: 'Atas',
    metricBottom: 'Bawah',
    metricLeft: 'Kiri',
    metricRight: 'Kanan',
    metricSafe: 'Area aman',
    toggleZone: 'Zona aman',
    toggleUi: 'UI platform',
    opacityLabel: 'Opasitas overlay',
    uploadBtn: 'Pilih gambar atau video',
    resetBtn: 'Reset',
    uploadHint: 'MP4, MOV, WebM, PNG, JPG atau WebP, diproses lokal',
    downloadTemplate: 'Unduh PNG 1080×1920 Transparan',
    downloadPreview: 'Unduh Pratinjau',
    bridgeTitle: 'Buat video 9:16 siap tayang dengan aman',
    bridgeBody:
      'Buat video produk sesuai bingkai feed seluler di AI Influencer Studio, lalu tambahkan metadata kepatuhan sebelum publikasi.',
    bridgePrimary: 'AI Influencer Studio',
    bridgeSecondary: 'Penanda Kepatuhan',
    tableTitle: 'Referensi piksel zona aman 1080×1920',
    thPreset: 'Preset',
    errUnsupportedType:
      'Format file tidak didukung. Gunakan MP4, MOV, WebM, PNG, JPG atau WebP.',
    toastTemplateDone: 'Template PNG 1080×1920 transparan diunduh',
    toastPreviewDone: 'Pratinjau PNG diunduh',
    toastExportFailed: 'Gagal mengekspor PNG. Coba gunakan browser lain.',
    stepsTitle: 'Tiga langkah cek tata letak 9:16',
    steps: [
      {
        title: 'Pilih preset platform',
        body: 'Beralih antara TikTok Organik, Ads & Shop, Reels, Shorts, atau kotak universal 3 platform.',
      },
      {
        title: 'Masukkan gambar atau video',
        body: 'Periksa posisi judul, hook, wajah, dan teks subtitle terhadap koordinat overlay di browser.',
      },
      {
        title: 'Ekspor overlay PNG',
        body: 'Unduh panduan transparan 1080×1920 untuk CapCut, Premiere Pro, DaVinci, atau Figma.',
      },
    ],
    faqTitle: 'Pertanyaan umum',
    faq: [
      {
        q: 'Apakah video atau gambar saya diunggah ke server?',
        a: 'Tidak. Pemrosesan pratinjau dan pembuatan template PNG sepenuhnya berlangsung di memori browser Anda tanpa mengunggah file.',
      },
      {
        q: 'Apa beda TikTok Organik dengan TikTok Ads & Shop?',
        a: 'Konten organik membutuhkan ruang bawah sekitar 420 px, sedangkan iklan dan tautan Shop memperluas area bawah hingga 660 px.',
      },
      {
        q: 'Preset mana yang cocok untuk TikTok, Reels, dan Shorts sekaligus?',
        a: 'Gunakan 3 Platform (area aman 768×960 px) untuk memenuhi batas atas, bawah, kiri, dan kanan yang paling ketat.',
      },
      {
        q: 'Bagaimana cara memakai PNG transparan di CapCut atau Premiere?',
        a: 'Taruh file 1080×1920 di track paling atas saat menyusun teks dan subtitle, lalu sembunyikan atau hapus sebelum ekspor akhir.',
      },
      {
        q: 'Apakah ukuran zona aman sama persis di setiap ponsel?',
        a: 'Sedikit berbeda tergantung rasio layar dan panjang caption, jadi sisakan sedikit ruang tambahan di dalam batas aman.',
      },
    ],
    related: [
      { label: 'Pengunduh Video TikTok', href: TOOL_PATHS.id.video },
      { label: 'Pengunduh Foto TikTok', href: TOOL_PATHS.id.photo },
      { label: 'Generator Transkrip TikTok', href: TOOL_PATHS.id.transcript },
      { label: 'Unduh Foto Profil TikTok HD', href: TOOL_PATHS.id.avatar },
      {
        label: 'Penanda Kepatuhan AI Amazon',
        href: STANDALONE_TOOL_PATHS.id.complianceTagger,
      },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
      { label: 'Semua Alat', href: TOOLS_HUB_PATHS.id },
    ],
  },
}
