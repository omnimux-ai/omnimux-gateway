# 阶段 3：三种模式规格、1 核多钩结构与延迟露出轮播

基于阶段 1 真源与阶段 2 拆解，先确定唯一主模式并写出可机检计划 JSON，通过校验脚本后才进入画布与生成。

## 1. 三种创作模式对照

| `mode` | 适用场景 | 推荐时长 / 页数 | 核心节奏结构 | 主分发渠道（`distributionChannel`） |
| --- | --- | --- | --- | --- |
| `social-video` | TikTok / Reels / Shorts / 抖音自然流、创始人账号、低粉冷启动测试或矩阵号 | `15` 至 `35` 秒 | 3 至 5 个可替换 0–3s 钩子 + 1 段共享核心演示（3–18s）+ 轻 CTA | `tiktok-organic` / `reels-organic` / `shorts-organic` / `douyin-organic` / `matrix-test` |
| `evergreen-paid` | Meta / TikTok Spark Ads 等持续投放买量素材 | `20` 至 `45` 秒 | 3 至 5 个痛点/反差测试钩子 + 1 段共享核心演示与证据叠加 + 透明 CTA | `meta-paid` / `tiktok-spark` / `creator-seed` |
| `launch-carousel` | TikTok Photo Mode / 小红书 / Instagram 多页图文冷启动 | `5` 至 `8` 页 | 第 1 页纯痛点或反常识封面（禁露品牌/下载引导）→ 第 3 至 5 页首次自然引入 App → 末页保存/转发触发 | `tiktok-photo` / `xiaohongshu` / `instagram-carousel` |

## 2. 视频模式：`1 Shared Core Demo × 3–5 Swappable Hooks`

冷启动与投放测流最大的浪费是每次换开头都要重做整条视频。统一拆成模块化两段：

1. **共享核心演示（`coreDemoShots[]`）**：只精做 1 套，推荐覆盖 3 至 18 秒的核心交互演示（校验脚本上限：`social-video` `3..25s`，`evergreen-paid` `3..35s`）。
   - **视觉爽点时间点**：`visualPayoffAtSec <= 3.0`，确保观众刚看完钩子切入演示的前 3 秒内就能看到真实界面变化。
   - **必须包含真实 UI 镜头**：至少 1 个镜头满足 `showsDenseAppUi: true` 且 `uiFidelity` 为 `real-screen-recording`、`real-screenshot-overlay` 或 `motion-code-ui`。
   - **口播语速预算**：中文口播 ≤ `5.0` 字/秒，英文口播 ≤ `3.2` 词/秒；单镜时长不足时精简台词或拉长镜头，禁止硬塞加速配音。
2. **3 至 5 个可替换开场钩子（`hooks[]`）**：每个钩子时长严格控制在 `1.5` 至 `3.5` 秒之间，共享同一段 `coreDemoShots[]`，但必须采用不同切入角度（避免同义改写）：
   - **反差痛点型**：先摆出旧方法狼狈耗时画面，再给出 1 句直觉痛点；
   - **结果前置型**：第 0.5 秒直接亮出 App 生成后的惊艳结果界面，再反问「怎么做的」；
   - **高频踩坑型**：戳破一个真实用户在选同类工具时的常见误区；
   - **成本/时间对照型**：仅引用已核实 `evidence` 的客观对比（如步骤数从 6 步降到 2 步）；
   - **真实情景切片型**：通勤、厨房、深夜加班等具体生活瞬间的自然口语开场。
3. **禁用宣传册慢热钩子**：校验脚本会直接拦截 `"Tired of ... Meet ..."`、`"Introducing ..."`、`"大家好今天推荐"`、`"一款改变生活的 App"` 等泛化广告腔开场。

## 3. 图文模式：延迟露出轮播（`launch-carousel`）

原生图文信息流排斥第 1 页就硬贴产品 Logo 和下载口号的广告感：

1. **连续页码**：5 至 8 页，页码从 `1` 连续递增到 `N`。
2. **首屏反广告化**：第 1 页只抛情绪共鸣、具体痛点清单或可验证方法论，**禁止出现 App 名称、品牌词或「立即下载 / Link in bio」等硬广 CTA**。
3. **延迟进入点（`appFirstEntrySlide`）**：默认设为第 `3`、`4` 或 `5` 页，以「顺手在用的工具 / 我后来改用的办法」方式自然切入真实界面截图。如确有合理理由需在第 1 至 2 页露出（例如官方版本更新公告），必须在 `allowEarlyEntryReason` 写明原因。
4. **保存或转发触发（`saveOrShareTrigger`）**：明确至少 1 个让用户产生收藏/转发的理由（如可照做的清单模板、避坑对照表或参数速查页），避免通篇只讲功能按钮。

## 4. 生前预检门禁执行流程

将定稿计划保存为 `<workDir>/app-social-video-plan.json`（字段严格对齐 `schemas/app-social-video-plan.schema.json`，使用 camelCase 键名），运行：

```bash
node <skillDir>/scripts/validate_app_social_plan.mjs --plan <workDir>/app-social-video-plan.json --json
```

脚本会确定性检查 10 类问题（缺参/枚举越界、占位符残留、竞品样本与疑似投流预警、付费墙承诺错配、未核验证据与违规宣称、宣传册慢热钩子、1 核多钩时长与爽点约束、AI 瞎画密集 UI 与烧录字幕、轮播延迟露出与首屏泄露、语速超时与外部路径污染）。退出码为 `0` 后方可进入画布编排与生片阶段。
