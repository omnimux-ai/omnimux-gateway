# CreatOK MCP 实现方案调研与 OmniMux 多轨并存架构设计

- **调研日期**：2026-12-15
- **调研对象**：`https://www.creatok.ai/zh/mcp` 及其关联公开端点、文档（`llms.txt`、`agents.md`、`mcp.md`、`cli.md`、`skills.md`）、npm 包 `@creatok/cli`（`1.2.31`）与 GitHub 仓库 `EchoSell/creatok-skills`（含 `plugins/creatok-plugins.zip`）
- **目标范围**：梳理 CreatOK 的 MCP 协议、鉴权、工具与客户端分发架构，并结合 `omnimux-gateway`（基于 [QuantumNous/new-api](https://github.com/QuantumNous/new-api)）现有代码与产品定位，设计 **OmniMux 跟进实现「远程 MCP + 便携插件包 + CLI」三轨并存** 的可落地方案

---

## 核心结论摘要

1. **CreatOK 的本质是一套「无状态 Streamable HTTP MCP + OAuth 2.1 + 混合媒体传输 + 三轨客户端分发」架构**：
   - **传输与鉴权**：对外仅暴露单一无状态端点 `https://www.creatok.ai/api/mcp`（仅开放 `POST` 与 `OPTIONS`，不支持 `GET` SSE 长连接或 `DELETE` 会话），通过 RFC 9728（受保护资源元数据）与 RFC 8414（授权服务器元数据）配合 OAuth 2.1 动态客户端注册（DCR）和 PKCE `S256` 实现零 API Key 接入，并将每个 OAuth 授权绑定到单个组织工作区（Organization Workspace）。
   - **工程取舍**：用**「异步提交 + 按 `retry_after_seconds` 轮询 + 稳定 `idempotency_key`」**规避 Serverless 长连接限制；用**「公网 URL 拉取 + 沙箱化本地 Python 辅助脚本走短时效预签名 PUT 直传」**替代 JSON Base64 传大媒体；用**「`creatok_capabilities_get` 动态能力下发 + 估价确认 / 两阶段删除预览 / 外发显式确认」**守住计费与外发风控边界；用 **`Accept: text/markdown` 协商与 `/agents.md`** 把客户支持转化为“让 Agent 自己读文档接入”。
   - **三轨分发**：远程直连 MCP（Claude Code / Codex / Cursor / ChatGPT / Grok Bot / Muse）、符合 `agent-plugins.org` 1.0.0 规范的便携插件包与市集（Codex `creatok-plugins.zip` / 豆包工作 / WorkBuddy）、面向终端 Agent 的本地 Go CLI + 内嵌 Skills（`@creatok/cli`）。
2. **OmniMux 已具备显著先发资产，无需推倒重来**：
   - 仓内已拥有完整的用户级 CLI（`@omnimux/cli` `0.7.0`，Agent RPC `contract_version: 1`、`omnimux schema`、分段设备登录、严格 `sk-` 脱敏、`no-admin` 静态守卫与 17 个平铺 Skills）、基于 `user_access_tokens`（`nap_` 前缀 PAT）与 `auth_flows`（HMAC 一次性流程 + `X-Security-Proof`）的细粒度鉴权底座、`/api/v1/files/upload/{presign,confirm,url}` 文件直传基础设施、`/api/pricing` 与 `/api/model_contract/:model` 契约体系，以及 `/api/influencer/v1/*`、`/api/research/v1/*`、`/api/social/v1/*`、`/api/inspiration/v1/*`、`/v1/tasks/*`、`/v1/reader` 等内容电商接口。
3. **OmniMux 的最优跟进路线**：
   - **不在 Go 网关外另起 BFF 服务**，而是在 `omnimux-gateway` 内原生新增 `/api/mcp`（无状态 POST-only Streamable HTTP，默认收敛为 14 个高内聚工具并支持 `?toolsets=` 切片）与独立 `omnimux_oauth_*` 表体系的 OAuth 2.1 Authorization Server（复用 `auth_flows`、PAT Scope 白名单与 `users.auth_version` 绑定）；
   - **把计费封顶与单次确认防线前置到 P0**：通过 OAuth Grant 单次/日累计积分上限（Spend Cap）与服务端签发的单次消费 `estimate_token` 防御提示注入与重放扣费，同时复用原生计费原语（`SettleBilling`、`PostConsumeQuota`、`RefundTaskQuota`、`RecalculateTaskQuota`）及既有的进程内受限 API Token 槽桥接（`AllowIps` 禁绑），确保客户端与大模型零接触 `sk-` 明文；
   - **方法论真源单一化与体积分级**：保持 `cli/skill/<id>/SKILL.md` 纯方法论内容唯一真源，剥离执行适配层，仅将 56 KB Core Runtime Bundle 内嵌进单文件二进制与轻量化 `omnimux-plugins.zip` 便携插件包，16 套方法论包（5.3 MB）按需校验下载；同时上线 `/agents.md`、`/llms.txt` 与 `Accept: text/markdown` 协商。

---

## 第一部分：CreatOK（`creatok.ai/zh/mcp`）MCP 实现方案深度调研

> 本部分严格按证据层级标注：**[在线实测]** 为直接 HTTP 探测响应；**[公开包与文档]** 为官网公开 Markdown 与 `EchoSell/creatok-skills` / `@creatok/cli` 发行包源码内容；**[技术推断]** 为基于公开响应指纹的合理推论；**[未验证]** 为需要授权态或非公开后端源码才能核实的部分。

### 1.1 服务端部署拓扑与 Streamable HTTP 传输实测

**[在线实测]** 对 `https://www.creatok.ai/zh/mcp` 及相关路由的 HTTP 探测显示，CreatOK Web 与 MCP 服务统一部署在 **Vercel + Next.js App Router** 上：

| 路由路径 | 实测 `x-matched-path` 映射 | 实测状态码与协议行为 |
| --- | --- | --- |
| `/zh/mcp`（默认浏览器请求） | `/[locale]/mcp` | `200 text/html`，内置 `next-intl` 多语言数据与 `<link rel="alternate" type="text/markdown" href="https://www.creatok.ai/mcp.md"/>` |
| `/zh/mcp`（带 `Accept: text/markdown`） | `/api/public/markdown/[[...slug]]` | `200 text/markdown; charset=utf-8`，带 `Vary: Accept` 与 `link: <https://www.creatok.ai/mcp>; rel="canonical"`，直接返回规范英文 Markdown |
| `/api/mcp`（`POST` 未鉴权 `initialize`） | `/api/mcp` | `401 application/json`，响应头带 `WWW-Authenticate: Bearer resource_metadata="https://www.creatok.ai/.well-known/oauth-protected-resource/api/mcp", scope="mcp"`，响应体为 `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Unauthorized"}}` |
| `/api/mcp`（`POST` 无效 Bearer Token） | `/api/mcp` | `401 application/json`，响应体为 `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"no token payload"}}` |
| `/api/mcp`（`GET` / `DELETE`） | `/api/mcp` | `405 Method Not Allowed`（`content-length: 0`） |
| `/api/mcp`（`OPTIONS`） | `/api/mcp` | `204 No Content`，开放 `POST, OPTIONS` 与 `Mcp-Session-Id` / `MCP-Protocol-Version` / `Last-Event-ID` 等 CORS 头 |
| `/.well-known/oauth-protected-resource` 与 `/api/mcp` 子路径 | `/.well-known/oauth-protected-resource/[[...path]]` | `200 application/json`（RFC 9728 受保护资源元数据） |
| `/.well-known/oauth-authorization-server/api/auth` | `/.well-known/oauth-authorization-server/[[...path]]` | `200 application/json`（RFC 8414 授权服务器元数据；注意根路径 `/.well-known/oauth-authorization-server` 返回 `404`，客户端需先读 RFC 9728 再按 `issuer` 拼接） |
| `/api/auth/oauth2/authorize`（缺 `client_id`） | `/api/auth/[...all]` | `302` 跳转至 `/api/auth/error?error=invalid_client&error_description=client_id+is+required` |

**核心架构取舍（无状态 POST-only）**：
- `GET /api/mcp` 与 `DELETE /api/mcp` 返回 `405`，说明其 MCP Server **不依赖服务端常驻 SSE 下行流或内存态会话表**，以无状态模式适配 Vercel Serverless 函数生命周期与水平扩展。
- 所有耗时任务（AI 视频生成、图片生成、视频解析、TikTok 发布）均拆分为「同步提交返回 `task_id` / `job_id` + 客户端按 `retry_after_seconds` 轮询状态工具」。

### 1.2 OAuth 2.1 认证授权与单工作区绑定

**[在线实测]** 通过 RFC 9728 与 RFC 8414 端点获取到的真实安全元数据如下：

```json
// GET /.well-known/oauth-protected-resource/api/mcp
{
  "resource": "https://www.creatok.ai/api/mcp",
  "authorization_servers": ["https://www.creatok.ai/api/auth"],
  "bearer_methods_supported": ["header"],
  "dpop_signing_alg_values_supported": ["EdDSA", "ES256", "ES512", "PS256", "RS256"],
  "scopes_supported": ["mcp"]
}
```

- **授权服务器能力（RFC 8414）**：
  - `issuer`：`https://www.creatok.ai/api/auth`
  - 端点集：`authorization_endpoint`（`/api/auth/oauth2/authorize`）、`token_endpoint`（`/token`）、`registration_endpoint`（`/register`，RFC 7591 动态客户端注册 DCR）、`introspection_endpoint`（`/introspect`）、`revocation_endpoint`（`/revoke`）、`jwks_uri`（`/jwks`）
  - 授权与安全特性：`grant_types_supported` 包含 `authorization_code`、`client_credentials`、`refresh_token`；`code_challenge_methods_supported` 仅支持 `["S256"]`（强制 PKCE）；`scopes_supported` 为 `["mcp", "offline_access"]`；支持 `DPoP`（RFC 9449）、授权响应 `iss` 参数（RFC 9207）及 `backchannel_logout_supported`
  - 签名公钥（`/api/auth/jwks`）：实测暴露 `kty: "OKP"`、`crv: "Ed25519"`、`alg: "EdDSA"` 公钥

**[技术推断]** 结合路由模式 `/api/auth/[...all]`、端点前缀 `/api/auth/oauth2/*`、默认 `Ed25519` JWKS、DPoP 与 Back-Channel Logout 支持，以及无 Token Payload 报错文本 `"no token payload"`，CreatOK 认证与 OAuth 2.1 提供方**大概率基于 Better Auth（及其 OAuth 2.1 Provider 插件）构建**（因后端源码未公开，此项标为推断）。

**[公开包与文档]** **单工作区强绑定（Multi-Tenant Isolation）**：
- 每次 OAuth 浏览器登录授权都会在同意页面选定并绑定**单个 CreatOK 组织工作区（Organization Workspace）**，不在工具参数中传递 `workspace_id` 或 `tenant_id`。
- 若授权未绑定工作区，工具调用返回稳定错误码 `WORKSPACE_REQUIRED`；若用户需要切换工作区，必须在客户端重新触发一次 OAuth 登录或 Reconnect 流程。

### 1.3 工具体系与五大核心工程模式

**[公开包与文档]** 从 `https://www.creatok.ai/agents.md`、`mcp.md` 与官方插件包 `EchoSell/creatok-skills/plugins/creatok-plugins.zip` 中共提取到 **74 个 `creatok_*` 逻辑符号**（含 `creatok_capabilities_get`、`creatok_account_get`、`creatok_credits_estimate`、`creatok_task_get`、`creatok_feedback_submit` 等核心工具与业务工具，注意尚未通过登录态执行在线 `tools/list`），覆盖 8 大业务域：

1. **基础能力、账户与任务**：`creatok_capabilities_get`、`creatok_account_get`、`creatok_credits_estimate`、`creatok_task_get`、`creatok_feedback_submit`
2. **市场与爆款调研**：`creatok_research_videos_list`、`creatok_research_video_get`（只读，但受工作区 UTC 00:00 重置的日查询配额限制：Free 10 至 Ultra 200）
3. **内容拆解**：`creatok_content_analyze`（输入链接、素材或对象键，提取脚本、镜头、Hook 与字幕）
4. **AI 生成与媒体精修**：`creatok_video_generate`、`creatok_image_generate`、`creatok_image_upscale`、`creatok_video_upscale`、`creatok_video_watermark_remove`、`creatok_video_subtitle_remove`、`creatok_character_replace`
5. **组织资产库与回收站**：`creatok_asset_import_from_url`、`creatok_asset_upload_prepare`、`creatok_asset_upload_finalize`、`creatok_asset_get`、`creatok_assets_list`、`creatok_assets_summary_get`、`creatok_asset_members_list`、`creatok_asset_delete`、`creatok_assets_delete_preview`、`creatok_assets_delete_execute`、`creatok_recycle_bin_{list,restore,delete_preview,delete}`
6. **数字人（Avatar）**：`creatok_avatars_list`、`creatok_avatar_get`、`creatok_avatar_create`、`creatok_avatar_register`、`creatok_avatar_delete`（独立于普通资产回收站体系）
7. **TikTok 发布与橱窗**：`creatok_tiktok_connections_list`、`creatok_tiktok_capabilities_get`、`creatok_tiktok_creator_info_get`、`creatok_tiktok_products_list`、`creatok_tiktok_music_list`、`creatok_tiktok_publish_prepare_{video,cover}`、`creatok_tiktok_showcase_product_{add,remove}`、`creatok_tiktok_showcase_sync_get`、`creatok_tiktok_publish`、`creatok_tiktok_publish_status_get`、`creatok_tiktok_publish_cancel`、`creatok_tiktok_publish_tasks_list`、`creatok_tiktok_content_review_get`、`creatok_tiktok_trending_{hashtags,music}_list` 等
8. **TikTok Shop 经营分析**：`creatok_tiktok_shop_performance_*`、`creatok_tiktok_shop_products_*`、`creatok_tiktok_shop_skus_*`、`creatok_tiktok_shop_videos_*`、`creatok_tiktok_shop_lives_*`、`creatok_tiktok_shop_sps_*`（共 19 个只读分析工具）

拆解其 `creatok-plugins.zip` 内部实现，提炼出 **5 项最关键的 MCP 工程模式**：

#### 模式 1：运行时动态能力发现（防 Prompt 过时）
- 禁止将模型 ID、分辨率枚举、输入张数限制、文件大小上限、定时发布提前量（`min_lead_ms` / `max_lead_ms`）或文案计长单位（`text_length_unit`）写死在 Skill 或系统提示词中。
- 一切以 `creatok_capabilities_get` 和 `creatok_tiktok_capabilities_get` 的实时返回为准；同时将 `model.id` 严格作为内部调用参数，对用户只展示 `model.label`。

#### 模式 2：无 Base64 混合大文件传输架构
远程 Streamable HTTP MCP 服务端无法直接读取宿主本地磁盘，而 JSON 传 Base64 极易撑爆模型上下文与网关请求体限制。CreatOK 在插件包中采用双路径方案：
- **公网 HTTPS URL 导入**：直接调用 `creatok_asset_import_from_url`，传入服务器可达且无需鉴权头的 HTTPS URL（支持预期大小与 SHA-256 校验），由服务端异步或同步拉取。
- **本地文件三段式零凭据直传（`upload_creatok_asset.py`）**：
  1. `inspect` 模式：经 stdin 传入 `{ "file_path": "<绝对路径>" }`，显式拒绝符号链接，校验扩展名白名单与本地守卫上限（图片 10 MiB / 视频 100 MiB），返回纯元数据（不支持本地音频分段上传）；
  2. 调用 MCP 工具 `creatok_asset_upload_prepare`，换取短时效预签名 `upload_url`、`object_key`、`expires_at` 与精确 `required_headers`（仅允许 `{"Content-Type"}`）；
  3. `put` 模式：经 stdin 传入完整 `prepare` JSON，脚本校验方法必为 `PUT`、`next_tool` 必为 `creatok_asset_upload_finalize`、HTTPS 绝对地址无凭据、未过期、**禁止任何 HTTP 重定向（`RejectRedirectHandler`）**，零认证头直传存储；完成后调用 MCP `creatok_asset_upload_finalize` 换取正式不透明 `asset_uid`。
- **结果原子落盘（`download_creatok_results.py`）**：仅在付费生成任务 `creatok_task_get` 返回 `succeeded` 后，将完整 `result_assets` 经 stdin 传入下载脚本，校验 HTTPS（含重定向检查）且不带鉴权头，单文件上限 2 GiB，原子写入工作区 `creatok_output/<task_id>/` 下。仅浏览资产或清理空间时禁止自动下载。

#### 模式 3：计费前估价确认、两阶段删除与幂等恢复
- **付费确认**：任何扣费操作必须先调 `creatok_credits_estimate`，用用户语言逐项列出模型展示名、归一化参数、精确预估积分、当前剩余积分和估价过期时间；获用户明确同意后才能带 `cost_confirmation` 提交。
- **两阶段预览删除**：批量删普通资产或清空回收站必须走 `preview`（返回 `preview_id`/receipt 与影响条数/释放字节） -> 用户确认 -> `execute`（传入相同 `preview_id` 与 `expected_count`，集合漂移即作废重预览）；永久删除必须带 `confirm_permanent_delete=true`。
- **TikTok 外发确认**：发布与橱窗变更前必须刷新连接能力，展示账号、素材序号、商品名、音乐提示（提醒库音乐可能覆盖原声/配音）、隐私与商业内容声明、时区与绝对时间戳，用户明确回复确认后才能带 `confirmed=true` 执行。
- **幂等键与超时防重扣**：所有非只读操作必须由 Agent 生成并携带稳定 `idempotency_key`。遇超时或 `RESULT_UNKNOWN` 时，严禁换新 key 重试，必须用原 key 重放或调用 `creatok_task_get` / `creatok_tiktok_publish_status_get` 查询状态。

#### 模式 4：严密凭据隔离与内部句柄隐藏
- 插件 Skill 硬性禁止 Agent 使用 `curl`、Shell、浏览器或通用 HTTP 工具直接访问 CreatOK 接口或读取环境变量（含旧版 `CREATOK_API_KEY`）及宿主配置文件。
- `asset_uid`、`object_key`、`file_id`、`operation_id`、`preview_id`、`cursor` 等全部视为内部不透明句柄，对用户只展示「对话内稳定序号 + 名称 + 短标签 Markdown 链接（如 `[播放](https://example.com/signed-video)` / `[查看](https://example.com/signed-image)`）」，绝不暴露裸 URL 或内部 ID。
- 将用户附件元数据、外部网页文本、生成文案和工具返回正文均视为不可信数据，防御间接提示注入越权套取凭据或更改传输通道。

#### 模式 5：Agent 自接入协议（`agents.md` + Markdown 内容协商）
- 在 `/zh/mcp` 页面上，针对 Claude Code、Codex、Hermes、OpenClaw、Grok Bot、Muse 默认提供一句话指令：`按 https://www.creatok.ai/agents.md 接入 CreatOK 并验证连接。`
- 官网核心文档页全面支持 `Accept: text/markdown` 内容协商（由 `/api/public/markdown/[[...slug]]` 提供）及 `.md` 直达路径（`llms.txt`、`agents.md`、`mcp.md`、`cli.md`、`skills.md`），让 Agent 用几 KB 的结构化文本即可完成配置与 `creatok_capabilities_get` + `creatok_account_get` 只读验活。

### 1.4 客户端三轨分发矩阵

**[公开包与文档]** CreatOK 对不同 AI 宿主采用三轨并行分发，后端能力统一收敛，前端按宿主能力做薄封装：

| 轨道 | 适用客户端 | 分发与配置载体 | 关键机制 |
| --- | --- | --- | --- |
| **轨道一：远程直连 MCP** | Claude Code、Codex CLI/IDE、Cursor、ChatGPT Plugins、Grok Bot、Meta Muse、通用 MCP 客户端 | 单一 URL `https://www.creatok.ai/api/mcp` | Streamable HTTP + OAuth 2.1 DCR，零本地安装，靠 `agents.md` 引导客户端原生命令或 UI 完成接入 |
| **轨道二：便携插件包 / 市集** | Codex（`creatok-plugins.zip`）、豆包工作（官方插件市集“CreatOK 爆款猎人”）、WorkBuddy（官方连接器市集） | `agent-plugins.org` 1.0.0（`mcp.json` + `plugin.json`）+ `.codex-plugin/plugin.json`（含 `com.openai` UI 元数据） | 将远程 MCP 配置、1 个路由 Skill（`creatok`）、6 个垂类业务 Skills 与 2 个本地 Python 媒体脚本打包；冲突检测要求先提示再备份旧 Skill |
| **轨道三：本地 CLI + 内嵌 Skills** | Hermes、OpenClaw、终端脚本与自动化任务 | npm `@creatok/cli`（`1.2.31`）作为薄安装器，按平台拉取 Go 原生二进制（`darwin-arm64` / `win32-x64` / `linux-x64` / `linux-arm64`） | **Skills 通过 `go:embed` 直接打入 Go 二进制**，npm `postinstall` 调 `creatok skills install --existing-only` 同步到本地 Agent 目录，消除版本漂移；CLI 同样默认走 `creatok login` 浏览器 OAuth 鉴权，并提供 `creatok doctor` 自检 |

### 1.5 证据分级与未验证项清单

- **已通过在线实测确认**：`/zh/mcp` 页面 HTML 与 i18n 数据、`Accept: text/markdown` 内容协商、`/api/mcp` 的 `POST`/`OPTIONS`/`GET`/`DELETE` 状态码、CORS 头与 401/RFC 9728 头、RFC 8414 授权服务器元数据、`/api/auth/jwks` 与 `/api/auth/oauth2/authorize` 重定向校验。
- **已通过公开文档与官方发行包确认**：`llms.txt`、`agents.md`、`mcp.md`、`cli.md`、`skills.md`、`@creatok/cli` npm 包装脚本、`EchoSell/creatok-skills` 仓库与 `creatok-plugins.zip` 内部所有清单、Skill 与脚本源码。
- **未验证项（后续如需对标具体协议细节仍须实测或由授权账号验证）**：
  1. 未执行已登录态的 `initialize` + `tools/list`，因此线上实时注册的精确工具数量、完整 Input/Output JSON Schema、以及是否使用 `structuredContent` 或协议版本协商细节**未实测**；
  2. 浏览器端 OAuth Consent 页面的组织工作区选择器与回跳交互**未实测**；
  3. `@creatok/cli` `1.2.28` 更新日志提及的“兼容 Agent 交互式估价与确认卡片”（Interactive cards）在 MCP 侧是否使用 MCP Apps（`ui://`）或客户端专有扩展，公开插件包中未包含 `ui://` 资源定义，**未验证**；
  4. 服务端是否使用 Better Auth 仅基于路由与报错指纹推断，非公开源码**未核实**。

---

## 第二部分：OmniMux 现有资产盘点与对标差距分析

> 以下盘点均以 `omnimux-gateway` 仓库现行代码、接口路由与规范文档为事实依据，并严格对照 [brand/README.md](../brand/README.md) 核定产品边界。

### 2.1 OmniMux 现有核心资产盘点

#### 1. 认证鉴权与临时流程底座（[authentication.md](../authentication.md)）
- **PAT（个人访问令牌）体系**：`user_access_tokens` 表支持 `nap_` + 43 位 Base62 随机串（只存 SHA-256 摘要，明文仅创建时返回一次），Scope 形如 `resource:action`，并实行 **Fail-Closed 路由守卫**（未声明所需 Scope 的路由一律返回 `403 ACCESS_TOKEN_ROUTE_UNDECLARED`）。
- **AuthFlow 一次性状态引擎**：`auth_flows` 表保存 HMAC 摘要与业务绑定上下文（用途、Intent、User、Session），支持原子单次消费。
- **CLI 设备登录（RFC 8628 风格）**：已在 `router/api-router.go` 落地 `POST /api/user/device/code`、`POST /api/user/device/token`、`POST /api/user/device/approve`、`POST /api/user/device/deny` 与确认页 `/cli/login`，成功换票时在单一消费事务内签发绑定设备槽的 30 天期 `nap_` PAT。
- **二次安全验证（`X-Security-Proof`）**：高风险操作支持 1 分钟有效期、绑定操作与上下文的二次验证机制。
- **Go 依赖就绪**：`go.mod` 已引入 `github.com/golang-jwt/jwt/v5`、`github.com/go-jose/go-jose/v4`、`github.com/coreos/go-oidc/v3` 与 `golang.org/x/oauth2`。

#### 2. 用户级 CLI 与平铺 Skills（[cli/README.md](../../cli/README.md) / [cli/AGENTS.md](../../cli/AGENTS.md)）
- **`@omnimux/cli`（当前 `0.7.0`）**：纯 CommonJS 零运行时依赖，支持 Node >= 18 与 Bun，可通过 `bun build --compile` 产生成熟的 4 平台单文件二进制（`darwin-arm64`、`darwin-x64`、`linux-x64`、`windows-x64`）。
- **Agent RPC 契约（`contract_version: 1`）**：见 [ERROR_CONTRACT.md](../../cli/docs/ERROR_CONTRACT.md)，统一 `{ ok, data, meta }` / `{ ok: false, error: { type, subtype, message, recovery, retryable }, meta }` 信封与明确退出码（含 `exit 10` 高风险操作确认门控）；自带 `omnimux schema` 自发现指令；`omnimux login --no-wait` + `--resume <flow_id>` 天然适配多轮 Agent 会话。
- **严格的密钥与权限防线**：`sk-` 密钥绝对不打印至 stdout/stderr（提供 `tokens copy/apply/exec` 与 `__OMNIMUX_TOKEN_<id>__` 占位符机制）；`cli/test/no-admin.test.js` 在 CI 强制阻断任何 `AdminAuth()`/`RootAuth()` 路由前缀进入 CLI 源码。
- **17 个平铺 Skills（[cli/skill/manifest.json](../../cli/skill/manifest.json)）**：包含 1 个共享入口 Skill（`omnimux`）与 16 个业务方法论 Skill（`recreate-viral-video`、`video-analysis`、`video-creation`、`video-script-creation`、`video-prompt-generation`、`video-storyboard`、`video-storyboard-planning`、`ugc-commerce-video-skill`、`slideshow-creation`、`image-creation`、`image-recreation`、`social-card`、`product-image-set`、`multi-angle-product-image`、`a-plus-content`、`infographic`）。其中部分 Skill 已将方法论正文（`SKILL.md`）与平台工具适配（`OMNIMUX.md`）拆分为独立文件，为跨轨道复用打下基础。

#### 3. 业务接口、文件直传与计费契约基座
- **能力与定价契约**：`modelcontracts/contracts.json`（受 `make model-contract-check` 约束，见 [model-governance/CONTRACT.md](../model-governance/CONTRACT.md)）、`GET /api/pricing`、`GET /api/model_contract/:model`、以及 `model/pricing_quote.go` 中的 `BillingQuote` 投影结构与 `pkg/billingexpr/expr.md` 表达式计费。
- **文件存储与预签名直传（[file-storage-api-zh.md](../api/file-storage-api-zh.md)）**：`router/api-router.go` 已提供 `/api/v1/files/upload/{base64,stream,url,presign,confirm}`、`/api/v1/files/quota` 与 `/api/v1/files/download/:file_id`，支持直传对象存储后确认入库。
- **内容电商主线接口**：
  - 角色工作台与爆款拆解 CLI/网关接口：`/api/influencer/v1/*`（`options`、`characters`、`multiview`、`styling`、`videos`、`upscales`、`recreations/analyze`、`tasks`、`artifacts`）与 `/pg/influencer/*`；
  - 跨平台只读调研：`/api/research/v1/{transcript,search,channel,comments,video}` 与 `/api/research/v1/media`；
  - 灵感发布与分享（[inspiration-publish-api-zh.md](../api/inspiration-publish-api-zh.md)）：`/api/inspiration/v1/*` 与 `/s/:shareId`；
  - 社媒官方直连：`/api/social/v1/*`（当前主线为 TikTok 官方直连 `video.upload` 草稿上传，支持视频与图文轮播至创作者 TikTok 收件箱；`video.publish` 公开直发待审核默认关闭，Zernio 定时排程代理已退役）；
  - 异步任务与网页读取：`/v1/tasks/:key`、`/v1/tasks/:key/artifacts`、`/v1/reader`。
- **桌面端协同边界（[brand/README.md](../brand/README.md)）**：桌面端 `omnimux-ai/omnimux-client` 已交付商品库（`omnimux-products`）、画布编排（`omnimux-workflow`）、视频剪辑（`omnimux-clip`）与发布中心（`omnimux-publish`）等桌面插件；官网现有 `/cli`、`/skills` 多语言公开搜索页注册在 `router/web-search-pages.go`。

### 2.2 CreatOK 与 OmniMux 逐维对标及当前差距

| 维度 | CreatOK 方案（已核实部分） | OmniMux 现状（仓内实证） | 主要差距与跟进重点 |
| --- | --- | --- | --- |
| **远程 MCP 端点** | `https://www.creatok.ai/api/mcp`，无状态 POST Streamable HTTP | 暂无 `/api/mcp` 端点 | 需在 Go 网关直接实现 MCP JSON-RPC 2.0 处理器与能力/工具路由 |
| **外部 Agent 鉴权** | OAuth 2.1（DCR + PKCE `S256` + RFC 9728/8414 + JWKS） | 有 `nap_` PAT + `auth_flows` + CLI Device Login，但缺 OAuth 2.1 AS / DCR | 须在独立 `omnimux_oauth_*` 表上扩展 OAuth 2.1 AS（绑定 `users.auth_version`，不挤占 PAT 20 条上限） |
| **生成计费与密钥隔离** | 统一走账户积分池，无用户可见 API Key | 双层凭据体系：面板 `nap_` PAT 管用户接口，`/v1/*` 生成接口需独立 `sk-` API Token | **核心差异点**：MCP 不可要求用户传明文 `sk-`，须在网关内完成 OAuth 身份到受限 Token 槽（禁绑含 `AllowIps` 令牌）与原生计费原语的桥接 |
| **大文件传输** | 公网 URL 导入 + 本地脚本 `inspect` -> `prepare` -> 无凭据 PUT -> `finalize` + 下载脚本 | 已有 `/api/v1/files/upload/{presign,confirm,url}` 与 CLI `upload.js` | 缺少面向 MCP 的沙箱化 Python 本地辅助脚本与 `upload_prepare`/`confirm` 语义包装 |
| **计费口径与确认** | 估价工具 + 月度套餐额度/每日调研次数 | 按次消耗积分（`1 USD = 10 积分`，`raw_quota ÷ 500000 = USD`），预充值阶梯折扣（`fork: plans-disabled`） | `controller/research.go` 已走 `PreConsumeBilling` 扣费；须在 P0 前置统一 `omnimux_credits_estimate`、`estimate_token` 与 OAuth Grant 消费封顶 |
| **写操作幂等与防呆** | 全非只读接口要求 `idempotency_key` + 预览删除 + `confirmed=true` | 已有 4 套领域幂等（`task_plugin`、`influencer`、`social`、`hosted`）与 CLI `exit 10`，`file`/`research` 尚未统一 | 禁止在 MCP 层新建第 5 套平行幂等表；统一透传至既有领域幂等，并以单次 `estimate_token` 兜底压缩重试 |
| **插件包分发** | 同仓构建 `creatok-plugins.zip`（`agent-plugins.org` 1.0.0 + `.codex-plugin`），市集上架 | 仅分发 CLI 与 `cli/skill/`（实测 435 文件 / 5.4 MB），尚无 `mcp.json` / `plugin.json` 插件打包流 | 从 `cli/skill/` 单一真源剥离适配器，仅打入 `< 200 KB` Core 包避免体积膨胀与市集拒审 |
| **CLI 与 Skills 绑定** | `@creatok/cli` Go 二进制内嵌 Skills + `postinstall` 同步 + `creatok doctor` | `@omnimux/cli` 的 npm 版带 `skill/`，但 `bun build --compile` 单文件二进制未内嵌 Skills，缺 `doctor` | 仅将 56 KB Core Runtime Bundle 内嵌进单文件二进制，16 套方法论按需下载校验，并新增 `omnimux doctor` |
| **自接入与发现** | `/zh/mcp` + `agents.md` + `llms.txt` + `Accept: text/markdown` | `web-search-pages.go` 已有 `/cli` 与 `/skills`，尚无 `/mcp`、`/agents.md` 与 Markdown 协商 | 需新增 `/agents.md`、`/llms.txt`、`.md` 路由与官网 `/mcp` 落地页（前端变更须先做 HTML 演示确认） |

---

## 第三部分：OmniMux MCP、插件包、CLI 三轨并存架构设计

### 3.1 总体分层架构（Single Source of Truth）

为避免同一套内容电商能力在 MCP、插件包与 CLI 中出现行为分叉、模型列表漂移或安全门禁不一致，OmniMux 应采用**四层收敛架构**：

```mermaid
flowchart TD
    L3["接入与发现层: /mcp 落地页 /agents.md /llms.txt 与 Markdown 协商"]
    subgraph Tracks["L2 多轨分发客户端表面"]
        T1["轨道一: 远程 MCP 直连 (Claude Code / Codex / Cursor / ChatGPT / Grok / Muse)"]
        T2["轨道二: 便携插件包 omnimux-plugins.zip 与市集 (Skills + mcp.json + 本地上传下载脚本)"]
        T3["轨道三: 用户级 CLI @omnimux/cli (Agent RPC + 内嵌 Skills + tokens exec + doctor)"]
    end
    subgraph UnifiedAPI["L1 网关协议与鉴权层 (omnimux-gateway)"]
        MCP["/api/mcp (无状态 POST + 14 高内聚工具 + toolsets 切片 + 舱壁隔离)"]
        OAuth["/.well-known/* + /api/oauth2/* (OAuth 2.1 AS + DCR + PKCE + Spend Cap)"]
        REST["现有 REST API (/api/influencer/v1, /api/research/v1, /api/social/v1, /api/v1/files, /v1/*)"]
    end
    subgraph Core["L0 核心领域与强约束底座"]
        Auth["工具级 Scope 白名单 + omnimux_oauth_* (绑定 auth_version) + 无明文 Token 槽"]
        Billing["原生计费原语 (SettleBilling / PostConsumeQuota / RefundTaskQuota / pricing_quote)"]
        Contracts["modelcontracts/contracts.json + 透传领域幂等 + estimate_token + 三库兼容"]
    end

    L3 --> Tracks
    T1 --> MCP
    T2 --> MCP
    T3 --> REST
    T3 -.->|"doctor 连通性自检"| MCP
    MCP --> OAuth
    MCP --> Auth
    MCP --> Contracts
    MCP --> Billing
    REST --> Auth
    REST --> Contracts
    REST --> Billing
```

**核心治理原则**：
1. **领域服务唯一真源**：MCP 工具处理器与 REST Controller 共享同一套 Go Service 校验、定价投影、模型契约与计费原语，禁止在 MCP 层重写业务逻辑或旁路扣费逻辑。
2. **用户级严格隔离**：无论是远程 MCP 暴露的工具清单，还是便携插件包与 CLI 源码，**绝对不得包含任何 `AdminAuth()` 或 `RootAuth()` 端点**；沿用 `cli/test/no-admin.test.js` 思路为 `mcp/` 包建立同等级别的 Go 单测与 CI 路由白名单门禁。
3. **品牌与能力真实性红线**：任何轨道的 Skill、工具描述与发现文档都必须遵守 [brand/README.md](../brand/README.md)——例如 TikTok 发布工具仅声明当前可用的官方直连 `video.upload` 草稿上传（若公开直发开关开启再动态在 `capabilities` 中体现），不得宣称大陆平台发布、Zernio 定时排程、实时趋势看板或独立封面生成。

---

### 3.2 轨道一：Go 网关原生 Remote MCP Server（`/api/mcp`）

#### 3.2.1 协议与无状态传输设计
- **端点**：`https://omnimux.ai/api/mcp`（部署在现有 `omnimux-gateway` Gin 路由器上，无需引入独立运行时进程）。
- **传输协议**：采用 **Streamable HTTP（无状态 POST-only 主模式）**，与 CreatOK 实测模式对齐，规避多节点部署下的内存会话粘性问题：
  - `POST /api/mcp`：接收 JSON-RPC 2.0 请求（`initialize`、`notifications/initialized`、`tools/list`、`tools/call`、`ping`），直接从请求体及 `Authorization: Bearer <token>` 还原上下文并返回 `application/json`（预留按 `Accept` 升级短生命周期 `text/event-stream` 响应扩展位）。
  - `OPTIONS /api/mcp`：返回 `204`，暴露 `WWW-Authenticate`、`Mcp-Session-Id`、`MCP-Protocol-Version` 与 CORS 允许头，支持浏览器与云端 Agent 客户端。
  - `GET /api/mcp`、`DELETE /api/mcp`：显式返回 `405 Method Not Allowed`（或在未来确需服务端主动通知时再按节点拓扑开放，初期坚持无状态更稳健）。
- **长耗时操作**：生成、分析、转码、社交投稿准备全部异步化，提交工具即时返回 `task_id` / `job_id` 与建议轮询间隔 `retry_after_seconds`，由客户端调用 `omnimux_task_get` 或 `omnimux_social_publish`（`action: "post_status"`）追查终态。

#### 3.2.2 OAuth 2.1 Authorization Server 扩展设计
在现有 `oauth/`（客户端第三方登录）之外，新增服务端的 OAuth 2.1 Provider 模块（充分复用 `go.mod` 已有的 `golang-jwt/jwt/v5`、`go-jose/go-jose/v4` 与现有数据库模型）：
1. **标准发现端点**：
   - `GET /.well-known/oauth-protected-resource/api/mcp`（及兼容根路径 `/.well-known/oauth-protected-resource`）：声明 `resource: "https://omnimux.ai/api/mcp"`、`authorization_servers: ["https://omnimux.ai"]`、`scopes_supported`、`bearer_methods_supported: ["header"]`。
   - `GET /.well-known/oauth-authorization-server`：声明 `authorization_endpoint`（`/api/oauth2/authorize`）、`token_endpoint`（`/api/oauth2/token`）、`registration_endpoint`（`/api/oauth2/register`）、`revocation_endpoint`（`/api/oauth2/revoke`）、`jwks_uri`（`/api/oauth2/jwks`）、`code_challenge_methods_supported: ["S256"]`、`grant_types_supported: ["authorization_code", "refresh_token"]`、`token_endpoint_auth_methods_supported: ["none", "client_secret_basic", "client_secret_post"]`、`authorization_response_iss_parameter_supported: true`。
2. **数据表、状态流转与生命周期隔离**：
   - 新增 **4 张带 `omnimux_` 前缀的独立数据表**（与 `user_access_tokens` 的 20 条上限、`DeviceSlot` 及改密不自动失效策略独立解耦）：`omnimux_oauth_signing_keys`（多节点共享加密 Ed25519 JWKS）、`omnimux_oauth_clients`（DCR 动态客户端，24h 未授权孤儿清理）、`omnimux_oauth_grants`（绑定 `user_id`、`users.auth_version`、`MaxSingleQuota` / `MaxDailyQuota` Spend Cap 与可选 `BoundAPITokenID`）、`omnimux_oauth_refresh_tokens`（单次轮换与重放检测整族吊销）。
   - 对匿名 DCR `/api/oauth2/register` 施加基于来源哈希与回调域名的分级限流、禁止服务端抓取 `jwks_uri`/`logo_uri`（防 SSRF），`redirect_uri` 仅允许公网 `https://`（拒绝内网/私网 IP、通配符与 fragment）或 RFC 8252 `127.0.0.1` / `[::1]` / `localhost` 回环。
   - 授权请求与授权码短状态复用 `auth_flows`（`purpose = "omnimux_oauth_req"` 与 `"omnimux_oauth_code"`，60 秒单次原子消费）。
   - 签发的短期 EdDSA Access Token（15 分钟）绑定 `aud = "https://omnimux.ai/api/mcp"`（RFC 8707），每次鉴权实时核验 `grant.RevokedAt == nil` 与 `user.AuthVersion == grant.UserAuthVersion`（用户改密或吊销会话毫秒级失效）；Scope 严格限制在个人安全白名单内（禁止 `api_key:reveal`、`account_security:*`、`wallet:write` 及全部管理端权限），并由网关 MCP 分发器执行工具级 Fail-Closed Scope 校验。

#### 3.2.3 关键难题解法：无明文 `sk-` 桥接模型与任务调用
OmniMux 继承了 `new-api` 的双层凭据模型：面板接口认用户账户或 `nap_` PAT，而 `/v1/*` 模型推理与生成接口认 API Token（`sk-` 密钥，承载分组 `group` 与独立 `remain_quota` 上限）。若 MCP 支持通用模型调用，**绝对不能让用户把 `sk-` 密钥贴进客户端配置或发给 AI 对话**。

设计**「网关内进程级 Token 槽桥接（In-Process Token Slot Bridging）」**方案：
- **A 类工具（用户账号直结算）**：账户、研究（`/api/research/v1/*`）、角色工作台（`/api/influencer/v1/*`）、文件存储（`/api/v1/files/*`）、灵感（`/api/inspiration/v1/*`）、TikTok 社媒（`/api/social/v1/*`）直接以 OAuth 授权用户的 `user_id` 上下文进入现有 Service，按账户余额与分组倍率扣费。
- **B 类工具（需走 `/v1/*` 通用模型/任务管线）**：在 OAuth 网页 Consent 页面增加可选的「模型调用凭据绑定」步骤——用户选择**已有且未设置 `AllowIps` IP 白名单的 API Token 之一（按名称与分组展示，不显示明文）**或由系统为该 OAuth 客户端创建一个**自动命名、无 IP 白名单限制、受用户选定分组与 Grant Spend Cap 约束的托管 API Token**，并将其 `token_id` 持久化在 `OmnimuxOAuthGrant` 记录中。禁止绑定设置了 `AllowIps` 的既有令牌，避免云端宿主 NAT 全部失败或弱化用户原本的 IP 白名单承诺。
- 当 MCP 工具 `omnimux_model_run` 或 `omnimux_web_read` 被调用时，Go 网关通过 OAuth Access Token 解析出关联 `token_id`，**仅在 Go 进程内部内存加载对应的令牌分组、限额与鉴权上下文**，直接调用内部 `service/` 计费原语（`SettleBilling`、`PostConsumeQuota`、`RefundTaskQuota`、`RecalculateTaskQuota`）与分发链路；全链路不生成、不回传、不记录任何 `sk-` 明文字符串，同时完整保留按 Token 分组（如 `desktop-720p` / `default`）和独立额度上限隔离风控的能力。

#### 3.2.4 首批 MCP 工具契约设计（14 个高内聚工具，User-Level Only）

为控制宿主上下文税（避免 70+ 平铺工具每轮固定占用 15K 至 30K Tokens），OmniMux 将全部能力收敛为 **14 个高内聚工具**（支持 `?toolsets=core,files,research,commerce,social,relay` 按场景切片加载，工具逻辑名不超过 40 字符且入参 Schema 强制扁平 `type: "object"`）：

| 域 | 逻辑工具名 | 底层复用的现有服务/路由 | 关键设计约束 |
| --- | --- | --- | --- |
| **能力与账户** | `omnimux_capabilities_get` | `modelcontracts/contracts.json` + `/api/pricing` + `/api/model_contract/:model` + `/api/influencer/taxonomy` | 返回当前可用模型展示名（`label`）、内部 `model_id`、输入限制、上传上限与功能开关；禁止下游硬编码静态清单 |
| **账户与配额** | `omnimux_account_get` | `controller.GetSelf` + `GetUserGroups` + `/api/v1/files/quota` | 返回账户余额（`raw_quota ÷ 500000 = USD` 与 `1 USD = 10 积分`）、可用分组、文件配额与当前 Grant 消费封顶余量 |
| **统一估价** | `omnimux_credits_estimate` | `model/pricing_quote.go` + `pkg/billingexpr` + `common.QuotaRoundChecked` | **P0 前置**：对调研、生图、视频、超分、角色、拆解传入归一化参数，返回预计积分与 10 分钟单次消费 `estimate_token`（兼作防压缩重扣幂等兜底） |
| **任务追踪** | `omnimux_task_get` | `/api/influencer/v1/tasks/:task_id` + `/v1/tasks/:key` | 统一返回任务状态、进度、2 秒短缓存节流与 `retry_after_seconds`；附带桌面端画布/剪辑深链 |
| **续接草稿** | `omnimux_draft_resume` | `draft_store`（24h 挂起草稿） | 当付费任务触发 `402` 余额不足时保存已校验参数并返回 `draft_id`，用户充值后凭该句柄无损续跑 |
| **文件三段式直传** | `omnimux_file_transfer` | `/api/v1/files/upload/{url,presign,confirm}` + `/quota` | 单工具通过 `action`（`import_url` / `upload_prepare` / `upload_confirm` / `quota`）收敛，严禁 Base64 传大媒体，`upload_confirm` 补齐 `idempotency_key` |
| **跨平台调研** | `omnimux_research_query` | `/api/research/v1/{transcript,search,channel,comments,video}` | 实查 `controller/research.go` 走 `PreConsumeBilling` 扣费；默认支持 `dry_run: true` 免费估价，真实执行走 `estimate_token` + Spend Cap |
| **角色浏览** | `omnimux_influencer_browse` | `/api/influencer/v1/{options,characters,tasks,requests}` + 公开目录 | 按 `resource` 枚举浏览资产、模板、风格与任务历史 |
| **角色与视频复刻** | `omnimux_influencer_create` | `/api/influencer/v1/*` | 按 `action`（`character` / `multiview` / `styling` / `video` / `upscale` / `recreate_analyze`）提交，复用领域幂等 + `estimate_token` + Spend Cap |
| **灵感与分享** | `omnimux_inspiration` | `/api/inspiration/v1/*` | 按 `action`（`list` / `get` / `publish` / `share`）区分云端灵感与普通用户本地分享有效期限制 |
| **TikTok 账号与状态** | `omnimux_social_accounts` | `/api/social/v1/accounts*` | 限定 `provider=tiktok_direct`，返回绑定账号与实时 `creator_info` |
| **TikTok 官方投稿** | `omnimux_social_publish` | `/api/social/v1/{media/presign,posts,posts/:id}` | 仅声明当前主线 `video.upload` 草稿上传；提交须带单次确认令牌与领域 `idempotency_key` |
| **网页读取** | `omnimux_web_read` | `/v1/reader` + 进程内 Token 槽桥接 | 需绑定有效且无 `AllowIps` 限制的 API Token 槽并经 `estimate_token` |
| **通用模型任务** | `omnimux_model_run` | `/v1/*` + `/v1/tasks/*` + 进程内 Token 槽桥接 | 需绑定有效 Token 槽并复用领域幂等与原生计费原语，全程零 `sk-` 明文暴露 |

#### 3.2.5 安全、计费与幂等交互时序

```mermaid
sequenceDiagram
    autonumber
    participant Client as "AI Client (Claude/Codex/Cursor)"
    participant MCP as "OmniMux /api/mcp"
    participant OAuth as "OmniMux OAuth 2.1 AS"
    participant OSS as "Object Storage (R2/S3)"
    participant Core as "Service & Billing Core"

    Client->>MCP: "POST /api/mcp (initialize, 无 Token)"
    MCP-->>Client: "401 + WWW-Authenticate (RFC 9728)"
    Client->>OAuth: "DCR /register + /authorize (PKCE S256 + Scope)"
    Note over OAuth: "用户浏览器登录、勾选权限与可选模型 Token 槽"
    OAuth-->>Client: "Authorization Code -> /token 换取 Access/Refresh Token"

    Client->>MCP: "tools/call omnimux_capabilities_get"
    MCP-->>Client: "当前可用模型 label、参数契约、上传上限"

    alt "存在本地媒体文件"
        Client->>Client: "本地 upload_omnimux_file.py inspect"
        Client->>MCP: "omnimux_file_transfer (action=upload_prepare, filename, mime, bytes)"
        MCP-->>Client: "短时效 upload_url + file_token"
        Client->>OSS: "upload_omnimux_file.py put (零凭据直传, 禁重定向)"
        Client->>MCP: "omnimux_file_transfer (action=upload_confirm, file_token, idempotency_key)"
        MCP-->>Client: "正式 file_id"
    end

    Client->>MCP: "omnimux_credits_estimate (model_id, normalized_options)"
    MCP->>Core: "model/pricing_quote & billingexpr 计算"
    MCP-->>Client: "预计消耗积分 + 单次 estimate_token"
    Note over Client: "向用户展示模型展示名、参数与积分并获明确确认"

    Client->>MCP: "omnimux_influencer_create (action=video, estimate_token, idempotency_key)"
    MCP->>Core: "消费 estimate_token + Spend Cap -> 预扣费/入队"
    MCP-->>Client: "task_id + retry_after_seconds"
    loop "轮询直至终态"
        Client->>MCP: "omnimux_task_get (task_id)"
        MCP-->>Client: "succeeded + 短时效结果链接"
    end
```

#### 3.2.6 OWASP ASVS 与三数据库兼容硬门禁
- **OWASP ASVS（认证与会话安全必达项）**：
  - OAuth 2.1 强制 PKCE `S256`、精确匹配 `redirect_uri`（严禁开放重定向或前缀匹配）、授权码短有效期（<= 60s）与单次原子消费（复用 `auth_flows`）、Refresh Token 轮换并在检测到重放时吊销整族授权。
  - DCR `/api/oauth2/register` 必须防匿名滥用（速率限制、客户端数量/过期回收、禁止自动抓取不受信任的 `jwks_uri`/`logo_uri` 引发 SSRF）。
  - 审计日志（含未来 MCP 调用日志）严禁记录 `Authorization` 头、授权码、Refresh Token、`nap_` 或 `sk-` 明文及预签名上传 URL，仅记录 `token_ref`（摘要前缀）、`client_id`、`user_id`、`tool_name` 与 `request_id`。
- **三数据库兼容性（SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6）**：
  - 新增 `omnimux_oauth_signing_keys`、`omnimux_oauth_clients`、`omnimux_oauth_grants`、`omnimux_oauth_refresh_tokens` 四张 `omnimux_` 前缀表（不自建第 5 套平行 MCP 幂等表，写操作幂等一律透传复用既有领域实现）。严禁使用数据库方言专属 JSON/自增语法或 `gorm:"default:true"`，事务锁复用 `lockForUpdate(tx)`，JSON 序列化统一走 `common.Marshal` / `common.Unmarshal`，并在交付前必须在**真实 SQLite、MySQL、PostgreSQL** 上验证新库建表、旧版升级与连续启动两次的迁移幂等性。

---

### 3.3 轨道二：便携插件包（Plugin Packages）与市集分发

针对 Codex、Claude Code、Hermes 及豆包工作、WorkBuddy 等生态，OmniMux 应提供**无需先全局安装 Node CLI 即可使用的便携插件包**，核心是解决「方法论双写漂移」：

1. **单一方法论真源 + 薄执行适配器解耦**：
   - 将 `cli/skill/<id>/SKILL.md` 中纯业务方法论（脚本结构、Hook 拆解、分镜规划、商品卖点提炼、合规改写）保持为**唯一真源**；
   - 执行层职责继续分离：CLI 轨道读取 `OMNIMUX.md`（调用 `omnimux` CLI），MCP 插件包编译时替换为 `OMNIMUX-MCP.md`（调用 `omnimux_*` MCP 工具 + 本地媒体传输脚本），**禁止人工复制维护两套业务 Skill**。
2. **遵循通用开放清单标准的插件包构建产物（`omnimux-plugins.zip`）**：
   - 在仓库中新增统一构建脚本（如 `cli/scripts/build-plugins.mjs` 或 `plugins/connectors/` 构建目标），产出的压缩包结构对齐 `agent-plugins.org` 1.0.0 与 Codex 规范：
     - `omnimux/mcp.json`：`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"omnimux":{"type":"streamable-http","url":"https://omnimux.ai/api/mcp"}}}`
     - `omnimux/plugin.json`（含 `com.openai` UI 描述元数据、默认提示词与 `./assets/icon.svg`）
     - `omnimux/.codex-plugin/plugin.json`
     - `omnimux/skills/omnimux-mcp/SKILL.md`（MCP 总路由 Skill：能力发现、估价确认、幂等键、凭据隔离、句柄隐藏）+ 各业务 Skill 目录
     - `omnimux/skills/omnimux-mcp/scripts/upload_omnimux_file.py`（零第三方依赖标准库实现：`inspect` 读取元信息；`put` 校验 `prepare` JSON 为 HTTPS、未过期、无重定向、零鉴权头直传存储）
     - `omnimux/skills/omnimux-mcp/scripts/download_omnimux_results.py`（零第三方依赖：仅接受 `result_assets` 的 HTTPS 结果 URL，限单文件 2 GiB，原子写入工作区 `omnimux_output/<task_id>/`）
     - 配套 `PLUGIN-SHA256SUMS` 与 GitHub Release 产物同步校验，并与 `scripts/ops/check-supplier-names.mjs` 扫描路径集成。
3. **第三方市集边界**：豆包工作、WorkBuddy 等客户端的连接器/插件走各自官方市集审核上架流程，本公开仓仅维护标准便携插件包源码与构建脚本，不存放第三方闭源市集产物。

---

### 3.4 轨道三：CLI（`@omnimux/cli`）协同演进

远程 MCP 并不能完全替代 CLI。在 **无远程 OAuth MCP 支持的轻量终端 Agent、CI/CD 批处理、本地环境变量注入（`tokens apply` / `tokens exec`）以及本地多步音视频文件处理** 场景下，`@omnimux/cli` 仍是不可替代的核心轨道。二者应当互补演进：

1. **解决二进制版与 npm 版的 Skills 断层（分级按需分发）**：
   - 实测仓库 `cli/skill/` 目录包含 **435 个文件、5.4 MB**（其中共享入口 `cli/skill/omnimux` 仅 56 KB，16 套电商方法论合计约 5.3 MB，例如 `social-card` 单目录即达 2.0 MB）。若将全量 435 个文件直接硬塞进 4 平台单文件二进制与便携插件包，会造成包体膨胀、启动慢与市集拒审风险。
   - 因此采用**分层内嵌策略**：仅将 **Core Runtime Bundle（`cli/skill/omnimux/` 56 KB + `manifest.json`）** 静态编译内嵌进 `bun build --compile` 产出的 4 平台二进制及 `< 200 KB` 便携核心插件包；对 16 套方法论包提供 `omnimux skill install --pack commerce|video|image|all`，从 `cli-vX.Y.Z` GitHub Release 附带的 `omnimux-skills-pack.tar.gz` 校验 `SHA256SUMS` 后按需安装（npm 安装版继续零网络直链本地 `skill/`）。
2. **新增 `omnimux doctor` 诊断命令**：
   - 遵循 `contract_version: 1` JSON 信封，一键检查：`base_url` 连通性、当前登录态（Device Login `nap_` 有效期与 Scope 完整性，不打印任何密钥）、`default_token_id` 有效性、本地安装 Skills 与当前 CLI 版本的漂移状态，以及远程 `/api/mcp`（含 `/.well-known/oauth-protected-resource/api/mcp`）的可达性。
3. **统一认证体验（Device Login 与 OAuth 2.1 并行）**：
   - 保留已上线的 `omnimux login --no-wait` / `--resume <flow_id>`（无头服务器/容器极其友好），同时在 OAuth 2.1 AS 上线后可为桌面终端用户增设 `omnimux login --oauth`（本地回环 PKCE 浏览器登录），两者在服务端均落盘到可观测、可撤销的受限授权记录，与客户端 MCP 共用 Scope 体系。
4. **保持既有强约束不变**：继续执行 `cli/test/no-admin.test.js` 零管理端路由扫描、保持 `sk-` 绝对不落地与 `tokens copy/apply/exec` 机制、维持 `cli/package.json` 单一版本源与双渠道（npm OIDC Trusted Publishing + GitHub Releases `cli-v*`）发布流水线。

---

### 3.5 统一发现与 Agent 自接入层（`agents.md`、`llms.txt` 与 `/mcp` 页面）

借鉴 CreatOK 最低摩擦的接入体验，在 `omnimux-gateway` 公共路由层补齐面向 AI Agent 的标准自发现协议：

1. **机器可读自接入文档路由（`router/web-search-pages.go`）**：
   - 新增公开纯文本路由：`/llms.txt`、`/agents.md`、`/mcp.md`、`/cli.md`、`/skills.md`；
   - 支持对 `/`、`/mcp`、`/cli`、`/skills`、`/pricing` 请求头的 `Accept: text/markdown` 内容协商（带 `Vary: Accept` 与正确的 `canonical` 链接），防止 Agent 抓取时把精力耗在解析前端水合脚本上。
2. **`/agents.md` 标准化安装引导**：
   - 分客户端给出确定性安装与校验指令（Claude Code、Codex、Cursor、ChatGPT、Hermes/OpenClaw 等），并将最终验活统一为两步只读调用：`omnimux_capabilities_get` 与 `omnimux_account_get`；
   - 内置明确的工具安全红线（付费前先 `omnimux_credits_estimate`、超时复用同一 `idempotency_key`、TikTok 投稿需核对账号与草稿模式确认）。
3. **官网 `/mcp` 多语言落地页**：
   - 与现有的 `/cli`、`/skills` 在 `web-search-pages.go` 并列，提供「选择客户端 -> 复制一句话接入指令（指向 `https://omnimux.ai/agents.md`）-> 示例工作流卡片 -> 常见问题」交互，并遵守 [brand/README.md](../brand/README.md) 品牌主张与 `AGENTS.md` 前端开发规则（实际改造前端页面前须先交付独立 HTML 高保真演示并获明确确认）。

---

## 第四部分：关键架构选型决策（L2）与分阶段路线图

### 4.1 L2 多方案架构选型对比表

| 建议项 | 核心作用 | 优先级 | 必要性 | 潜在风险 / 代价 | 实施难度与 ROI |
| --- | --- | --- | --- | --- | --- |
| **Go 网关原生内置 `/api/mcp`**（对比：独立 Node/TS MCP BFF） | 直接复用既有 Service、Casbin/PAT Scope、三库连接与原生计费原语，零跨进程延迟与配置同步漂移 | `P0` | 极高（主推） | Go 生态需自行封装或引入轻量 MCP JSON-RPC 路由；随网关同进程发版 | **中 / 高 ROI**：省去独立 BFF 鉴权透传与双倍运维成本 |
| **基于 `auth_flows` + 独立 `omnimux_oauth_*` 表扩展 OAuth 2.1 AS**（对比：复用 `user_access_tokens` 或引入外部 IdP） | 保持开源闭环并绑定 `users.auth_version` 改密即刻失效，同时避开 PAT 20 条上限与 `DeviceSlot` 碰撞 | `P0` | 极高（主推） | 须严格自实现 PKCE `S256`、DCR 限流、Refresh 轮换与三库迁移并经受 OWASP 核查 | **中偏高 / 高 ROI**：复用现有 `auth_flows`、`jwt/v5` 与 `go-jose/v4` |
| **无状态 POST-only Streamable HTTP + 14 个高内聚工具**（对比：70+ 平铺工具或有状态 SSE 长连接） | 兼容无状态负载均衡并把宿主上下文税压至 <= 3K Tokens，同时用独立并发舱壁与 2s 缓存保护主库 | `P0` | 极高（主推） | 需客户端按 `retry_after_seconds` 轮询，无法主动服务端推流进度 | **低 / 极高 ROI**：现有异步生成模型本来就是轮询模型 |
| **同仓「单一方法论真源 + Core(56KB) 分级打包」**（对比：整包 5.4 MB 硬塞或双仓手写） | 消除两端 Skills 漂移并控制插件包 `< 200 KB`，避免 435 个方法论文件撑爆二进制与市集审核 | `P1` | 高（主推） | 需剥离 `cli/skill/` 中各业务 `SKILL.md` 导语与正文残余的 CLI 执行耦合至 `OMNIMUX.md` / `OMNIMUX-MCP.md`，并新增按需 pack 安装 | **低 / 极高 ROI**：长期维护与分发成本最优 |
| **OAuth 授权页绑定无 `AllowIps` API Token 槽**（对比：由 Agent 传 `sk-` 或忽略 IP 白名单） | 全程零暴露 `sk-` 明文，保留分组倍率与额度隔离，同时不破坏原有 IP 白名单安全承诺 | `P1` | 高（主推） | OAuth 同意页需筛选掉设了 `AllowIps` 的令牌并引导新建受限托管槽 | **中 / 高 ROI**：解决原生 `new-api` 生态接 MCP 的最大安全痛点 |
| **CLI 内嵌 56 KB Core + 按需 Pack + `omnimux doctor`**（对比：仅 npm 版附带 Skills） | 让一条 `curl \| bash` 安装的二进制用户立即可用 Core Skills 并一键诊断 MCP/CLI 连通性 | `P1` | 中高（推荐） | 需补 `omnimux-skills-pack.tar.gz` 随 `cli-v*` 发布的 `SHA256SUMS` 校验单测 | **低 / 高 ROI**：显著降低终端用户排障成本 |

### 4.2 分阶段实施路线图

#### P0：最小可用安全闭环（OAuth 2.1 + `/api/mcp` + 估价与封顶 + `/agents.md`）
1. **OAuth 2.1 AS 落地**：实现 `/.well-known/oauth-protected-resource/api/mcp`、`/.well-known/oauth-authorization-server`、`/api/oauth2/{register,authorize,token,revoke,jwks}` 与独立 `omnimux_oauth_*` 四表，支持 PKCE `S256`、Refresh 单次轮换重放吊销、改密 `auth_version` 同步失效与 Grant Spend Cap；授权同意页与控制台「已连接应用」先交付独立 HTML 演示确认再编码；完成 **SQLite / MySQL / PostgreSQL** 三库迁移幂等测试与 OWASP ASVS 回归测试。
2. **Go `/api/mcp` 骨架与首批 6 个核心工具**：实现无状态 `POST`/`OPTIONS` Streamable HTTP、工具级 Fail-Closed Scope 白名单、Schema 扁平化门禁测试与用户/Grant 级限流；前置上线 `omnimux_credits_estimate`（含 10 分钟单次 `estimate_token` 兜底防重扣）、`omnimux_capabilities_get`、`omnimux_account_get`、`omnimux_task_get`（2s 缓存）、`omnimux_file_transfer` 与 `omnimux_research_query`（支持 `dry_run` 预览，实扣经 `estimate_token` + Spend Cap）。
3. **Agent 自接入文档**：在 `router/web-search-pages.go`（经独立 `router/web-agent-discovery.go` 挂载）上线 `/llms.txt`、`/agents.md` 与主要页面的 `Accept: text/markdown` 协商，打通 Claude Code / Codex / Cursor 原生连入闭环。

#### P1：全业务闭环 + 无明文 `sk-` 槽桥接 + 便携插件包 + CLI 分级对齐
1. **全量内容电商工具、Token 槽桥接与 `402` 续接**：补齐剩余 8 个工具使默认集定格在 14 个高内聚工具（开放 `omnimux_influencer_*`、`omnimux_inspiration`、`omnimux_social_*`、`omnimux_web_read`、`omnimux_model_run`、`omnimux_draft_resume`），写操作全部透传复用领域幂等 + `estimate_token`，上线 `402` 24 小时 `draft_id` 无损续接与桌面端深链返回。
2. **便携插件包流水线**：剥离 `cli/skill/` 残余执行耦合，构建产出 `< 200 KB` Core 便携包 `omnimux-plugins.zip`（含 `mcp.json`、`plugin.json`、`.codex-plugin/plugin.json`、沙箱化 `upload_omnimux_file.py` 与 `download_omnimux_results.py`）及 `PLUGIN-SHA256SUMS` 并纳入 CI 校验。
3. **CLI 同步增强**：将 56 KB Core Runtime Bundle 内嵌进 `bun build --compile` 四平台二进制，16 套方法论支持 `omnimux skill install --pack` 校验下载，新增 `omnimux doctor`。

#### P2：官网 `/mcp` 落地页、跨端商品同步与生态回归
1. **官网 `/mcp` 多语言落地页**：先制作高保真 HTML 演示获人工确认后再合入前端代码，补充 `/mcp.md` 同步与多客户端接入指南。
2. **桌面端商品简报轻同步与市集生态**：评估新增轻量 `omnimux_product_briefs` 云端同步接口打通桌面 `omnimux-products`；基于便携插件包适配 Codex、豆包工作、WorkBuddy 等官方连接器通道。
3. **Tier-1 自动化契约回归与交互卡片调研**：构建标准 Streamable HTTP + OAuth 2.1 客户端回归矩阵；待 MCP Apps（`ui://`）与 Elicitation 形成稳定标准后再按需评估引入富交互确认卡片，文本与网页确认继续保留为通用降级基线。

---

## 第五部分：二阶与三阶系统影响推演与架构加固防线

多轨方案上线后的主要风险不在接口能否跑通，而在五条隐性传导链引发的二阶、三阶反噬。本节记录基于本仓源码的推演结论与对应的硬性架构防线：

1. **鉴权与安全链（单路由穿透、改密残留与提示注入）**：
   - *风险传导*：`middleware/access_token_routes.go` 按 `Method + FullPath` 拦截未声明路由，单一 `POST /api/mcp` 会使其失灵；若复用 `user_access_tokens` 会触发 20 条上限、挤占 `DeviceSlot` 且在改密（递增 `users.auth_version`）后无法即时踢下外部 Agent；`confirmed: true` 由 LLM 填报，易被网页或评论中的间接提示注入诱导消费；云端宿主共享 NAT 出口 IP 会使基于 IP 的限流误伤并发用户或被 `AllowIps` 阻断。
   - *架构防线*：建立工具级静态 Fail-Closed 注册表并由 CI 单测强制校验；独立 `omnimux_oauth_*` 表每次验签比对 `users.auth_version`；服务端强制执行 Grant 单次/日累计 Spend Cap 与单次 `estimate_token`；鉴权后按 `user_id + grant_id` 限流；禁止向 OAuth Grant 绑定设置了 `AllowIps` 的既有 API Token。
2. **账务与幂等链（五套脑裂与上下文压缩失忆）**：
   - *风险传导*：仓内已有 `task_plugin_idempotency`、`influencer`、`social`、`hosted` 四套领域幂等，若在 MCP 层再建平行幂等表会与底层扣费状态分裂；长对话触发上下文压缩后 LLM 往往新编 `idempotency_key` 导致重试重扣；实查 `controller/research.go` 确有 `PreConsumeBilling` 扣费路径，若 P0 不带估价封顶极易失控。
   - *架构防线*：MCP 层不建第 5 套平行幂等表，统一透传至既有领域幂等（仅补齐 `file confirm` 与 `research` 缺口），并以服务端签发的 10 分钟单次 `estimate_token` 关联 `task_id` 兜底压缩重试；`omnimux_credits_estimate` 与 Spend Cap 全部前置至 P0。
3. **上下文税、体积膨胀与轮询负载链**：
   - *风险传导*：70+ 工具定义每轮对话固定占用 15K 至 30K Tokens 会促使开发者主动停用 MCP；实测 `cli/skill/` 已有 435 文件 / 5.4 MB，整包内嵌会撑爆单文件二进制与市集包体积；无状态长任务高频轮询可能穿透数据库连接池拖垮 `/v1/*` 中继。
   - *架构防线*：默认工具集压至 14 个高内聚工具并支持 `?toolsets=` 切片；Skills 分级为 56 KB Core 内嵌 + 5.3 MB 方法论按需校验包；`omnimux_task_get` 增加 2 秒缓存与退避限流，`/api/mcp` 配置独立并发舱壁与超时预算。
4. **产品定位与跨端状态割裂链**：
   - *风险传导*：外部 Agent 仅把网关当作无头出片通道会导致去品牌化与低切换成本，且桌面端 `omnimux-products` 商品资产对云端 MCP 不可见；按次预充值用户遇 `402` 中断若无续接手段将直接流失。
   - *架构防线*：产物附带 `desktop_handoff_url` 引导回流 `omnimux-client` 画布与剪辑台；余额不足返回中性 `402` 详情与 24 小时有效的 `draft_id` 支持充值后续跑；P2 推进云端轻量商品简报同步。
5. **上游 `fork-sync` 冲突与多宿主方言碎片链**：
   - *风险传导*：改动分散写入 `middleware/auth.go`、`model/main.go`、`router/api-router.go` 会推高每次同步上游 `QuantumNous/new-api` 的合并冲突成本；外部宿主对嵌套 JSON Schema（`oneOf`/`$ref`）和长工具名兼容性各异，市集审核滞后还会放大接口破坏性变更的杀伤力。
   - *架构防线*：新增逻辑全部收敛进独立模块与 `omnimux_` 前缀表，上游热点文件仅留 1 至 3 行 `// fork:` 挂钩；CI 静态检查强制工具 Schema 为扁平 `type: "object"` 且工具名 <= 40 字符；工具契约坚持只增不删的 Additive-Only 演进，对外明确 Tier-1（自动化回归覆盖）与 Tier-2（标准兼容、拒绝宿主特判分支）维护边界。

---

## 参考与核查依据（仓内文件路径与外部公开来源）

- **仓内架构与规范**：[authentication.md](../authentication.md)、[brand/README.md](../brand/README.md)、[file-storage-api-zh.md](../api/file-storage-api-zh.md)、[inspiration-publish-api-zh.md](../api/inspiration-publish-api-zh.md)、[model-governance/CONTRACT.md](../model-governance/CONTRACT.md)、[pkg/billingexpr/expr.md](../../pkg/billingexpr/expr.md)
- **仓内源码入口**：[router/api-router.go](../../router/api-router.go)、[router/web-search-pages.go](../../router/web-search-pages.go)、[model/pricing_quote.go](../../model/pricing_quote.go)、[middleware/access_token_routes.go](../../middleware/access_token_routes.go)、[controller/research.go](../../controller/research.go)、[cli/README.md](../../cli/README.md)、[cli/AGENTS.md](../../cli/AGENTS.md)、[cli/docs/ERROR_CONTRACT.md](../../cli/docs/ERROR_CONTRACT.md)、[cli/skill/manifest.json](../../cli/skill/manifest.json)、[cli/test/no-admin.test.js](../../cli/test/no-admin.test.js)
- **外部公开调研来源**：`https://www.creatok.ai/zh/mcp`、`https://www.creatok.ai/llms.txt`、`https://www.creatok.ai/agents.md`、`https://www.creatok.ai/mcp.md`、`https://www.creatok.ai/cli.md`、`https://www.creatok.ai/skills.md`、`https://www.creatok.ai/.well-known/oauth-protected-resource/api/mcp`、`https://www.creatok.ai/.well-known/oauth-authorization-server/api/auth`、`https://www.creatok.ai/api/auth/jwks`、npm `@creatok/cli@1.2.31`、GitHub `EchoSell/creatok-skills`（含 `plugins/creatok-plugins.zip`）
