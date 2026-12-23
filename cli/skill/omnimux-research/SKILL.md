---
name: omnimux-research
description: >-
  多平台爆款研究与视频提取：通过 OmniMux CLI 检索 YouTube、TikTok、Reddit、X、小红书、抖音、Instagram
  热门内容，分析创作者账号数据基线、提取 TikTok/YouTube 开场 Hook 字幕与高赞评论、抽取 8 平台可播放 MP4 视频
  （含微信视频号、抖音、小红书、快手、B站、TikTok、IG、X），以及将公开网页转为干净 Markdown。
  激活：搜爆款、查同行账号、提视频字幕/Hook、扒评论痛点、提取/下载多平台参考视频、抓商品详情页文案。
  不应激活：纯写剧本分镜（用 video-script-creation / video-analysis）、AI 生图生视频（用 omnimux-influencer / video-creation）。
metadata:
  version: "1.0.0"
  author: omnimux
  publicationStatus: public
  codeExecutionCore: false
  category: research
  tags: [research, transcript, video-extraction, social-data, web-reader]
  compatibility: OmniMux CLI flat skill under cli/skill/omnimux-research/. Pair with sibling skill `omnimux`.
---

# 多平台爆款研究与素材提取（OmniMux Research）

通过 `omnimux research` 与 `omnimux read` 获取真实、可核验的公开对标数据与素材，作为后续拆解（`video-analysis`）、爆款复刻（`recreate-viral-video` / `omnimux-influencer`）与图文创作的输入底座。

开始前确保已阅读 sibling skill **`omnimux`**（安装、登录、`doctor`、安全规则）；运行时绑定细节见 [`OMNIMUX.md`](OMNIMUX.md)。调研证据判据与四级事实边界见 [`references/research-evidence-methodology.md`](references/research-evidence-methodology.md)；跨境多平台规则与合规红线（与 `omnimux-client` 同步内核）见 [`references/ecom-platform-rules.md`](references/ecom-platform-rules.md)。

## 能力边界与路由

| 用户目标 | 使用命令 | 交付产物 |
| --- | --- | --- |
| 按关键词搜 7 平台热门帖子与互动数据 | `omnimux research search` | 含 `views`/`likes`/`comments`/`shares`/`duration_sec` 的标准化结构化榜单 |
| 看某位创作者近况与中位数基线 | `omnimux research channel` | 近期作品列表、`median_metric`、`max_metric`、`duration_split` |
| 提 TikTok / YouTube 开场 Hook 台词与时间轴 | `omnimux research transcript` | 开头秒级字幕文本、`segments`、`source_tier`（可选 `--asr-fallback`） |
| 扒高赞评论痛点 / FAQ / 购买异议 | `omnimux research comments` | 按点赞排序的高赞评论列表 |
| 提取或下载 8 平台可播放 MP4 视频 | `omnimux research video` | 清晰度变体元数据及原子校验后的本地 MP4（`--output`） |
| 抓取竞品独立站/商品页/文章为 Markdown | `omnimux read` | 干净 Markdown / JSON 文本（支持 CSS 选择器过滤） |

## 作业流程

1. **先做轻量检索或预览**：检索与提取前可加 `--dry-run` 校验参数与平台支持，不误消耗高成本回退（如 `--asr-fallback` 仅在确实缺少平台字幕且用户需要时开启）。
2. **用数据说话，不编造指标**：仅汇报工具实际返回的播放量、互动中位数、评论原文与字幕文本；未开启 `--asr-fallback` 且 `has_captions=false` 时，明确说明无原生字幕并征询是否启用音频开头识别。
3. **素材合规与交接**：
   - 使用 `research video --output ./ref.mp4` 提取参考视频后，可直接接入 `omnimux influencer recreate analyze --video ./ref.mp4` 或交给 `video-analysis` / `recreate-viral-video` 做结构拆解与原创改编。
   - 仅在拥有合法授权时使用下载素材；不要把他人原片直接冒充原创发布。
4. **遇限流或平台拦截不盲目重试**：遇到 `api/rate_limited` 按 `retry_after_sec` 退避；遇到 `api/unsupported_platform` 或 `api/upstream_blocked` 如实向用户报告受阻平台与替代路径。
