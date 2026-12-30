# OmniMux 品牌与定位

本目录是本仓库品牌、文案与信息架构的现行依据。OmniMux 定位于 **「社交营销内容自动化工作台」（AI Social Marketing Content Automation Platform）**：以一套桌面端优先的本地工作台与统一 AI 网关，帮助创作者、品牌与增长团队跑通 **「情报拆解 → 品牌与资产 → 多形态内容生产 → 合规审校与适配 → 多平台分发排期 → 数据复盘」**，并支持通过熟悉的 AI 编程代理与开放接口编排流程。

**TikTok 跨境带货**不再作为唯一对外定位，而是与**海外社媒增长与 AI 代理自动化（X / YouTube / LinkedIn / Instagram）**并列的两大主力业务板块；消费级移动端 **Starmiro / 星镜拍**保持独立品牌心智。现行事实以已合入的落地页、桌面插件、网关实现与实际可用能力为准，不以历史研究、计划或记忆代替当前事实。

## 核心定位与矩阵分层

| 位置 | 中文 | English |
| --- | --- | --- |
| 品牌核心主张 | 社交营销内容自动化工作台 | AI Social Marketing Content Automation Platform |
| 主站首屏定位 | 面向创作者与企业的 AI 社交营销内容自动化工作台 | AI Social Marketing Content Automation Studio for Creators & Enterprises |
| 主站首屏描述 | 一套本地优先的 AI 社交营销内容自动化工作台，让品牌策略、角色形象与素材资产贯穿图文、口播与短视频生产。用你熟悉的 Agent，跑通海外社媒增长与 TikTok 跨境带货。 | One local-first AI social marketing content automation studio that carries your brand strategy, personas, and visual assets across posts, voiceovers, and short videos. Use the Agents you already know to run overseas social growth and TikTok commerce. |
| 角色落地页首屏（`/ai-influencer-studio`） | 让你的角色成为热门视频的主角 | Put your character in any trend |
| 可复用简介 | OmniMux 是面向创作者、品牌与增长团队的 AI 社交营销内容自动化工作台：统一收编多平台内容情报、品牌策略与数字资产库、无限画布与多轨剪辑、X 推文改写插件接口、AI 角色与视频复刻，以及 24 套 AI 代理接入指南，支持海外社媒增长（X / YouTube / LinkedIn / Instagram）与 TikTok 跨境带货双主力板块。 | OmniMux is an AI social marketing content automation studio for creators, brands, and growth teams. It brings together multi-platform content research, brand strategy and asset libraries, an infinite workflow canvas and multi-track editor, an X post-remake gateway plugin interface, AI character and video recreation, and 24 AI agent integration guides across overseas social growth (X, YouTube, LinkedIn, Instagram) and TikTok commerce. |
| 收费口径 | 按次消耗积分（支持预充值阶梯折扣加量包；可选套餐以价格区与钱包当前实际启用配置为准） | Pay-per-generation credits with volume top-up discounts (optional plans subject to active pricing and wallet configuration). |

### 1 个平台底座 + 2 大主力板块 + 1 个独立移动端

| 层级 | 范围 | 定位与职责 |
| --- | --- | --- |
| 平台底座 | `omnimux-gateway`（统一 AI 网关、`@omnimux/cli`、MCP）+ `omnimux-client`（桌面工作台） | 情报拆解、品牌/商品与视觉资产、多形态内容生产（视频/图文/口播/推文）、本地多平台运营与开放接口编排 |
| 主力板块 A（第二主力） | 海外社媒增长与 AI 代理自动化（X / YouTube / LinkedIn / Instagram） | 承接 AI 代理集成指南与多模态接口自然流量，聚焦品牌发声、创始人 IP、图文轮播、长短视频与跨平台改写 |
| 主力板块 B（首发成熟） | TikTok 跨境带货 | 保留选品筛选、三道合规门禁、爆款拆解复刻、带货图文视频与 TikTok 官方直连草稿投递 |
| 独立移动端 | Starmiro / 星镜拍 | 面向个人与出镜创作者的消费级移动应用，保持轻量化心智与独立区域配置，不承担企业级营销自动化叙事 |

## 品牌与网址绑定

对外资料统一使用品牌名 **OmniMux**、官网 **https://omnimux.ai/** 和上表的“可复用简介”。中文与英文各用同一份对应文本，不将首屏创意标题代替产品介绍。官网关于页、公开文档品牌页与官方社媒资料页相互链接；只有已核实归属的账号可列为官方入口。

准备公开收录的官网页面为首页、价格（`/pricing` 及公开可售的规范 live 模型详情页 `/pricing/<modelId>`；版本快照与需登录后访问的分组模型保持 `noindex`）、关于、隐私政策（`/privacy`）、服务条款（`/terms`），以及英文教程目录（`/guides`）、角色创建教程（`/guides/create-ai-character`）和参考视频教程（`/guides/recreate-video-with-your-character`），各用本页正式地址、独立标题和对应正文。教程返回完整静态 HTML，不生成其他语言的英文复制地址；应用入口文案维护七语言。创作工作区、登录、账户及其他应用页面排除收录。旧自定义法律页面（`/privacy-policy`、`/user-agreement`）保留访问，不列入网站地图。

`/pricing` 是高级模型价目目录，搜索标题为 `OmniMux Model Pricing | Generation Rates and Credits`。可选套餐在首页价格区，账户实际权益在钱包；教程不复制静态价格或余额。

## 桌面端与首页（omnimux.ai）

2026-10-27 起，桌面端落地页就是 `omnimux.ai` 的首页（`web/src/features/omnimux-landing/desktop/`）。原角色落地页迁到 `/ai-influencer-studio`，两套文案各自独立。`d.omnimux.ai` 301 跳转到 `omnimux.ai`。下载主 CTA 固定 `https://dl.omnimux.ai`。

| 项 | 首页（omnimux.ai） | 角色落地页（`/ai-influencer-studio`） |
| --- | --- | --- |
| 定位 | 社交营销内容自动化工作台：覆盖海外社媒增长与 TikTok 带货双板块 | 角色生成与参考视频复刻落地页 |
| 顶栏入口 | 文档、能力、**定价**、**灵感社区** | 定价与灵感为同页锚点，无独立入口 |
| 模型价目（`/pricing`） | 显式入口，默认 `desktop-720p` 分组 | 页面可直达但无入口、不进 sitemap、`noindex` |
| 灵感社区（`/inspiration`） | 显式入口 | 页面可直达但无入口、`noindex` |
| 收录 | 首页 `index,follow` + canonical，进 sitemap | 保持现有公开页与 sitemap |

### 已交付与未交付（统一收编盘点，按事实严格区分）

能力有两个落点，宣称已交付前须同时核对：网关（`router/` + `controller/` + `service/` + `plugins/tasks/`）与桌面端（`omnimux-ai/omnimux-client` 的 `app/dsh-plugin-desktop/preset/skeleton/package.json` `dsh.profile.bundles` 依赖链及 `plugins/plugins/<name>/`）。

| 能力 | 实际状态 | 对外口径 |
| --- | --- | --- |
| 统一 AI 网关与 24 套 AI 代理接入 | 已交付：40+ 上游协议、OpenAI 兼容 `/v1`、`@omnimux/cli`、Hosted/Stdio MCP 与文档站 24 篇代理集成指南 | 可写 |
| 多平台内容情报接口（`/api/research/v1/*`） | 已交付：检索/主页/视频/评论接口覆盖 6 至 9 个主流平台（抖音、小红书、视频号、快手、B 站、TikTok、YouTube、Instagram、X 等） | 可写，须区分按需拉取与静态示意趋势 |
| 视频拆解、复刻、角色与多角度设定图、灵感社区 | 已交付：`/pg/influencer/recreate/analyze` 与对应工作台能力 | 可写 |
| 桌面端通用内容与品牌模块（17 个非 TikTok 绑定模块） | 已交付：`omnimux-products`（实物与数字产品 + 6 模块品牌策略）、`omnimux-assets`、`omnimux-workflow`（无限画布）、`omnimux-clip`（多轨剪辑与动效）、`omnimux-video`、`omnimux-influencer`、`omnimux-inspiration`、`omnimux-bots`（定时任务与多代理协作） | 可写 |
| 桌面端本地多平台社媒运营（`omnimux-social`） | 已交付：10 平台本地发布适配器与数据采集器（TikTok / X / YouTube / Instagram / Facebook / 抖音 / 小红书 / 快手 / B 站 / 视频号）、错峰排期日历与风控检查 | 须明确为**桌面端本地执行能力**，不得混淆为云端官方直连 API |
| X 推文改写与回复编排（`x-tweet-writer`） | 插件与客户端服务接缝已交付（网关任务插件 `plugins/tasks/x-tweet-writer` 与客户端 `tweetWriter`）；**尚未在公共 `/api/pricing` 开放托管售卖** | 仅作架构与插件能力说明，不得写成公共托管接口已上线可购买 |
| TikTok 跨境带货垂直模块（`omnimux-tiktok-selection`） | 已交付：选品筛选、三道门禁与相关带货技能（作为可插拔垂直业务包归档） | 可写 |
| TikTok 官方直连云端发布 | 已交付：`tiktok_direct` `video.upload` 收件箱草稿上传（单视频与图文轮播 `MEDIA_UPLOAD`）；`video.publish` 公开直发待审核默认关闭（开启时默认 `SELF_ONLY`） | 须写明当前主线为收件箱草稿上传、公开直发默认关闭 |
| 非 TikTok 云端官方直连发布 API、云端定时队列与云端数据仓库 | **未实现**：Zernio 代理已退役（默认关闭返回 `410`）；YouTube / X / Instagram / LinkedIn 及国内平台尚无云端官方直连发布 API，亦无独立云端定时投递队列与自有指标仓库 | 不得写成已交付云端排期或云端多平台数据自动回流 |
| 实时爆款趋势榜单、独立封面生成、发布前自动合规预检 | **未实现** | 页面样例须标注为流程示意，不得列为已交付能力 |

## 收费与事实核验

现行计费为 **按次消耗积分（预充值阶梯折扣加量包）**；生产环境中旧订阅套餐已停用（`fork: plans-disabled` / `fork: payg-topup-ladder`），对外主推按需充值、按次消耗积分。实际充值阶梯折扣与账户权益以价格区、钱包及当前实际启用配置核验；不在品牌文档硬编码旧套餐名、固定金额或模型清单。

角色生图有登录后报价，视频生成入口尚未显示逐次预估价，不能承诺所有生成前都有精确报价。失败任务的积分退回以实际任务状态和退款记录为准，不把积分退款说成订阅款或真实支付退款。

## 对外禁用说法

| 禁用 | 原因 |
| --- | --- |
| 从策划到发布复盘全部无人值守全自动完成 | 云端多平台直连、云端定时队列与数据仓库尚未交付，且公开发布须人工确认 |
| 额度永不过期、只为成功成品付费、虚构已停用订阅套餐权益 | 不可替代实际充值阶梯、积分与扣费规则 |
| 将仅存在于网关插件或本地分支的能力写成公共托管 API 已开售 | 如 `x-tweet-writer` 尚未在公共 `/api/pricing` 上架 |
| 把桌面端本地社媒适配器说成“已支持抖音/小红书/视频号/X/YouTube 云端官方直连发布” | 两者边界不同，Zernio 已退役，当前云端官方直连仅限 TikTok 收件箱草稿 |
| 保证爆款、保证流量、保证转化或防封号免责 | 无法兑现 |
| 真实顾客或真实用户评价（指 AI 出镜人） | 不得伪造证言或冒充真人 |
| 看不出是 AI、免标注 | 不得规避海内外生成内容显式/隐式标识要求 |
| 官方合作、官方认证 | 必须有已核验资质 |
| 把静态示意数据写成实时趋势或客户成果 | 页面样例是流程示意，不是实时抓取，也不是客户案例 |
| 把尚未放入公开仓的组件写成「已开源」；「整个服务开源」「可完整自建 omnimux.ai」 | 公开源码按 AGPL-3.0 发布于 `omnimux-ai/omnimux-gateway` 与 `omnimux-ai/omnimux-client`；托管凭据、账本、运维与用户数据不开源；须保留 new-api 与 QuantumNous 归属 |

## 文件与权威关系

| 文件 | 用途 |
| --- | --- |
| [omnimux-brand-strategy.md](omnimux-brand-strategy.md) | 受众、任务、双主力板块与信息架构 |
| [landing-page-copy.md](landing-page-copy.md) | 当前页面结构、文案真源、已知冲突与验证路径 |
| [platform-introduction.md](platform-introduction.md) | 可复用的中英文产品介绍 |
| [marketing-agent-context.md](marketing-agent-context.md) | 营销智能体按需加载的上下文与演示边界 |
| [positioning-migration-2026-09-08.md](positioning-migration-2026-09-08.md) | 历史迁移记录，不是现行要求 |

先读取本入口，再按任务读取具体文档和实际实现。跨工作区写入与外部发布须有对应授权，生产发布须单独授权，合入文档不等于产品上线。
