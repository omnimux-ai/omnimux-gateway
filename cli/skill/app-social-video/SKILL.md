---
name: app-social-video
description: >-
  移动 App 与 SaaS 社媒短视频及启动图文轮播创作：串联竞品取证与投流陷阱审计（赞播比 < 0.5%）、2 秒视觉爽点锁定、5 类变现模式付费墙承诺对齐、1 核演示 × 3–5 可替换钩子矩阵、延迟露出轮播与真实 UI 保真规范。不应激活：普通实物电商带货（改用 ugc-commerce-video-skill）、无参考通用成片（改用 video-creation）、通用爆款参考视频安全改编（改用 recreate-viral-video）或通用多页种草图文（改用 slideshow-creation）。
metadata:
  version: "1.0.0"
  author: omnimux
  publicationStatus: public
  codeExecutionCore: false
  tags: [app-growth, saas, social-video, hooks, paywall-alignment, carousel, methodology]
  category: video
  compatibility: OmniMux CLI flat skill under cli/skill/app-social-video/. Pair with sibling skill `omnimux` for models/tokens/API execution.
---

# App 社媒短视频创作（App Social Promo Video）

## OmniMux shared

开始前阅读 sibling skill **`omnimux`**（CLI 安装、密钥、`tokens exec`）。不要在对话中暴露 `sk-`。CLI 命令绑定见 [`OMNIMUX.md`](OMNIMUX.md)。

本技能将移动 App 或 SaaS 的真实界面、核心爽点与商业模式转化为可测流的社媒短视频与启动图文轮播方案。本包仅提供纯方法论内核、结构契约与可选的零依赖计划校验辅助；不假称宿主拥有桌面端多轨剪辑器或无限画布。

## 适用边界与同族分工

| 技能 | 定位与分工 |
| --- | --- |
| `app-social-video`（本技能） | 移动 App / SaaS 社媒推广短视频（1 核多钩矩阵）与启动图文轮播（第 3–5 页延迟露出），含付费墙承诺对齐与投流陷阱审计 |
| `video-creation` | 通用口播与多镜视频成片创作 |
| `ugc-commerce-video-skill` | 实物电商 UGC 带货转化脚本与广告拆解 |
| `slideshow-creation` | 通用小红书 / TikTok Photo Mode 多页图文内容 |
| `recreate-viral-video` | 通用爆款参考视频安全改编与原创方案迁移 |

## 共享方法论内核与支持文件

按阶段按需读取：

| 文件 | 用途 |
| --- | --- |
| [`references/01-app-brief-and-paywall-truth.md`](references/01-app-brief-and-paywall-truth.md) | 阶段 1：App 真源采集、2 秒视觉爽点、5 类变现模式与付费墙承诺对齐 |
| [`references/02-benchmark-and-boost-audit.md`](references/02-benchmark-and-boost-audit.md) | 阶段 2：2–4 条真实对标拆解与 `< 0.5%` 疑似投流陷阱审计 |
| [`references/03-modular-hooks-and-carousel-spec.md`](references/03-modular-hooks-and-carousel-spec.md) | 阶段 3：三种模式规格、1 核多钩矩阵与第 3–5 页延迟露出轮播 |
| [`references/04-canvas-dag-and-ui-motion.md`](references/04-canvas-dag-and-ui-motion.md) | 阶段 4：三档制片路线、四列依赖拓扑、真实 UI 像素保真与 60fps 动效规范 |
| [`schemas/app-social-video-plan.schema.json`](schemas/app-social-video-plan.schema.json) | 计划 JSON（`app-social-video-plan.json`）结构契约 |
| [`validate-app-social-plan.mjs`](validate-app-social-plan.mjs) | 位于技能根目录的可选零依赖计划预检脚本（无 `scripts/` 目录） |

## 公开边界与质量红线

- 只基于对话可见材料、用户提供截图/录屏及已调用工具返回的真实数据做判断；严禁声称已观看无法访问的链接或编造竞品播放量、点赞率、商店星级与下载数。
- `hard-paywall` 与 `one-time-paid` 应用严禁在钩子、口播或轮播文案中宣称「免费 / 零费用 / free」。
- 展示高密度 App 界面的镜头（`showsDenseAppUi: true`）严禁设为 `ai-generated-ui`，必须保留真实录屏、截图叠加或确定性动效封装。
- 若用户需要完整剪辑装配，明确交付校验通过的计划 JSON、分镜/钩子脚本包与可选 CLI 生成素材，并说明外部 CLI 不含本地多轨剪辑器。

## 可选预检命令

```bash
node <skill_dir>/validate-app-social-plan.mjs --plan ./app-social-video-plan.json --json
```

## 运行边界

- 本 skill 只提供方法论上下文与可选静态校验辅助，不得强制 workflow、固定阶段机、provider 路由或工具选择。
- 涉及付费生图/生视频、长时任务或外部发布草稿推送前，必须先经用户明确确认。

## OmniMux runtime binding

Also read [`OMNIMUX.md`](OMNIMUX.md) for CLI research, webpage reading, model discovery, dry-run generation, and TikTok draft upload mapping. Methodology and evidence rules in this file and `references/` remain authoritative.
