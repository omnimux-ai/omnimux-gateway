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
import { TOOL_PATHS, type ToolKind, type ToolPageContent } from '../paths'

const ZH_FAQ: ToolPageContent['faq'] = [
  {
    q: '需要注册或安装软件吗？',
    a: '不需要。单条公开链接直接在浏览器里解析，首次使用会经过一次 Cloudflare 人机验证；图文打包下载需要登录。',
  },
  {
    q: '每天能用几次？',
    a: '为防止滥用，每日解析设有次数上限，次日 0 点（UTC）重置；登录后可获得更高每日额度。',
  },
  {
    q: '支持哪些链接？',
    a: '公开的 TikTok 视频、图文链接，包括 vm.tiktok.com、vt.tiktok.com 短链接和带文字的分享内容。私密、仅好友可见、已删除或有地区限制的内容无法解析。',
  },
  {
    q: '下载的文件是什么格式？',
    a: '视频为 MP4，图文为 TikTok 提供的原始图片格式（JPEG 或 WebP），按帖子顺序编号。',
  },
  {
    q: '可以拿去商用或二次发布吗？',
    a: '视频版权属于原作者。请只保存你有权使用的内容，用于学习参考时注明出处；需要可商用的素材，可以用 OmniMux 以你自己的角色重新生成。',
  },
  {
    q: '会保存我解析过的链接吗？',
    a: '为防止滥用，我们会短期记录请求次数和视频编号用于限额与缓存，不保存视频文件。详见隐私政策。',
  },
]

const ZH_TRANSCRIPT_FAQ: ToolPageContent['faq'] = [
  {
    q: '提取出的字幕从哪里获取？',
    a: '直接读取公开 TikTok 视频附带的 WebVTT 原生字幕轨，涵盖作者上传字幕与平台生成的自动字幕。',
  },
  {
    q: '为什么有些视频提示无原生字幕？',
    a: '纯音乐、作者关闭字幕或图文帖在 TikTok 原始数据中不含字幕轨。此时页面会如实保留原帖配文复制与 MP4 下载入口。',
  },
  {
    q: '需要注册或安装软件吗？',
    a: '不需要。单条公开链接直接在浏览器完成提取，首次使用经过一次 Cloudflare 人机校验；登录账号后还可直接使用 AI 一键翻译与视频拆解。',
  },
  {
    q: '每天能用几次？',
    a: '为防止滥用，每日解析设有次数上限且与站内 TikTok 下载工具共享，次日 0 点（UTC）重置；登录后可获得更高每日额度。',
  },
  {
    q: '支持哪些字幕导出格式？',
    a: '支持直接复制时间轴或纯文本全文，也可以导出标准 TXT、SRT 与 VTT 字幕文件。',
  },
  {
    q: '会保存我解析过的链接或视频吗？',
    a: '不保存视频文件，仅短期记录请求次数与最多 30 分钟缓存结果用于限流防刷。详见隐私政策。',
  },
]

export const zhCN: Record<ToolKind, ToolPageContent> = {
  video: {
    path: TOOL_PATHS['zh-CN'].video,
    title: 'TikTok 视频下载 — 保存为 MP4 | OmniMux',
    description:
      '粘贴公开 TikTok 视频链接或短链接，无需注册或安装软件，直接在浏览器解析并保存为 MP4 文件。下载后可在 OmniMux 拆解并复刻为带货视频。',
    h1: 'TikTok 视频下载',
    subtitle: '粘贴公开 TikTok 视频链接，保存为 MP4',
    stepsTitle: '三步保存 TikTok 视频',
    steps: [
      {
        title: '复制链接',
        body: '在 TikTok 视频页点「分享」→「复制链接」，短链接和完整链接都可以',
      },
      { title: '粘贴并解析', body: '粘贴到上方输入框，点「解析」' },
      { title: '保存', body: '预览确认后下载 MP4 到本机' },
    ],
    faqTitle: '常见问题',
    faq: ZH_FAQ,
    related: [
      { label: 'TikTok 图文下载', href: TOOL_PATHS['zh-CN'].photo },
      { label: 'TikTok 字幕提取', href: TOOL_PATHS['zh-CN'].transcript },
      { label: 'TikTok 头像下载', href: TOOL_PATHS['zh-CN'].avatar },
      { label: 'AI 网红工作室', href: '/ai-influencer-studio' },
    ],
  },
  photo: {
    path: TOOL_PATHS['zh-CN'].photo,
    title: 'TikTok 图文下载 — 保存原图 | OmniMux',
    description:
      '粘贴公开 TikTok 图文链接或短链接，无需安装软件，在浏览器按帖子顺序保存原始 JPEG/WebP 图片。下载后可在 OmniMux 拆解并复刻为带货视频。',
    h1: 'TikTok 图文下载',
    subtitle: '粘贴公开 TikTok 图文链接，按顺序保存原图',
    stepsTitle: '三步保存 TikTok 图文',
    steps: [
      { title: '复制链接', body: '在 TikTok 图文帖点「分享」→「复制链接」' },
      { title: '粘贴并解析', body: '粘贴到上方输入框，点「解析」' },
      { title: '保存', body: '单张保存，或登录后打包下载全部' },
    ],
    faqTitle: '常见问题',
    faq: ZH_FAQ,
    related: [
      { label: 'TikTok 视频下载', href: TOOL_PATHS['zh-CN'].video },
      { label: 'TikTok 字幕提取', href: TOOL_PATHS['zh-CN'].transcript },
      { label: 'TikTok 头像下载', href: TOOL_PATHS['zh-CN'].avatar },
      { label: 'AI 网红工作室', href: '/ai-influencer-studio' },
    ],
  },
  transcript: {
    path: TOOL_PATHS['zh-CN'].transcript,
    title: 'TikTok 字幕提取 — 导出 TXT 与 SRT | OmniMux',
    description:
      '粘贴公开 TikTok 视频链接，提取原生字幕与时间戳文稿，支持纯文本复制及 TXT、SRT、VTT 导出，便于拆解爆款脚本后在 OmniMux 复刻。',
    h1: 'TikTok 字幕提取',
    subtitle: '粘贴公开 TikTok 视频链接，提取多语种原生字幕与时间戳文稿',
    stepsTitle: '三步提取 TikTok 视频字幕',
    steps: [
      {
        title: '复制视频链接',
        body: '在 TikTok 视频页点「分享」→「复制链接」，短链接和分享文案都能解析',
      },
      {
        title: '提取字幕',
        body: '粘贴链接后点「提取字幕」，读取视频附带的原生字幕轨',
      },
      {
        title: '复制或导出',
        body: '切换时间轴与纯文本视图，筛选台词并导出 TXT、SRT 或 VTT',
      },
    ],
    faqTitle: '常见问题',
    faq: ZH_TRANSCRIPT_FAQ,
    related: [
      { label: 'TikTok 视频下载', href: TOOL_PATHS['zh-CN'].video },
      { label: 'TikTok 图文下载', href: TOOL_PATHS['zh-CN'].photo },
      { label: 'TikTok 头像下载', href: TOOL_PATHS['zh-CN'].avatar },
      { label: 'AI 网红工作室', href: '/ai-influencer-studio' },
    ],
  },
  avatar: {
    path: TOOL_PATHS['zh-CN'].avatar,
    title: 'TikTok 头像下载 — 原图保存 | OmniMux',
    description:
      '输入公开 TikTok @用户名、主页链接或分享短链，预览并下载未裁切高清方图头像原图，同时展示公开粉丝数与作品数。',
    h1: 'TikTok 头像下载',
    subtitle: '输入公开 @用户名、主页链接或分享短链，保存高清原图头像',
    stepsTitle: '三步保存 TikTok 头像',
    steps: [
      {
        title: '复制账号或链接',
        body: '复制博主的 @用户名、主页网址或任意 vm.tiktok.com 分享短链。',
      },
      {
        title: '解析头像原图',
        body: '粘贴到上方输入框后点击获取头像，读取未裁切的原始方图。',
      },
      {
        title: '保存原图',
        body: '可在浏览器放大查看细节，随后保存原始方图到本地设备。',
      },
    ],
    faqTitle: '常见问题',
    faq: [
      {
        q: '需要注册或安装软件吗？',
        a: '不需要。单次查询直接在浏览器完成，首次使用会进行一次 Cloudflare 安全校验，每日额度与其余 TikTok 工具共享并在 00:00 UTC 重置。',
      },
      {
        q: '支持查询私密账号头像吗？',
        a: '不支持。仅能读取公开可访问的 TikTok 账号头像，私密、注销或受限账号无法返回图片。',
      },
      {
        q: '为什么有时拿到的头像小于 1080×1080？',
        a: '工具直接返回原账号上传的最高分辨率方图；如果账号本身上传的是小图，系统不会凭空拉伸放大。',
      },
      {
        q: '下载的头像可以用于商业用途或复刻吗？',
        a: '版权与肖像权归原账号所有。请仅用于已获授权或参考用途，严禁未经许可冒用他人身份或克隆形象。',
      },
      {
        q: '会保存我查询过的链接和头像图片吗？',
        a: '不保存任何图片文件。为防止滥用，仅对公开基础信息做最长 30 分钟短期缓存并统计当日调用次数。详见隐私政策。',
      },
    ],
    related: [
      { label: 'TikTok 图文下载', href: TOOL_PATHS['zh-CN'].photo },
      { label: 'TikTok 视频下载', href: TOOL_PATHS['zh-CN'].video },
      { label: 'TikTok 字幕提取', href: TOOL_PATHS['zh-CN'].transcript },
      { label: '全部工具', href: '/zh/tools' },
      { label: 'AI 网红工作室', href: '/ai-influencer-studio' },
    ],
  },
}
