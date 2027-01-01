<div align="center">

<img src="./web/public/logo.png" alt="OmniMux" width="96" />

# OmniMux Gateway

**开源 Go AI 网关、零泄露 Agent RPC CLI（`@omnimux/cli`）与带官方引文出处的模型能力契约。**

*基于开源项目 [QuantumNous/new-api](https://github.com/QuantumNous/new-api)（`v1.0.0-rc.44` 基线，新增 277+ 个独立工程提交）。*

<p align="center">
  <a href="./README.md">English</a> |
  <strong>简体中文</strong>
</p>

<p align="center">
  <a href="./LICENSE">
    <img src="https://img.shields.io/github/license/omnimux-ai/omnimux-gateway?color=brightgreen" alt="AGPL-3.0 License">
  </a>
  <a href="https://www.npmjs.com/package/@omnimux/cli">
    <img src="https://img.shields.io/npm/v/@omnimux/cli?label=%40omnimux%2Fcli&color=blue" alt="@omnimux/cli on npm">
  </a>
  <a href="https://github.com/omnimux-ai/omnimux-gateway/actions/workflows/ci.yml">
    <img src="https://github.com/omnimux-ai/omnimux-gateway/actions/workflows/ci.yml/badge.svg" alt="CI Status">
  </a>
  <a href="https://github.com/omnimux-ai/omnimux-gateway/releases">
    <img src="https://img.shields.io/github/v/release/omnimux-ai/omnimux-gateway?include_prereleases&color=brightgreen" alt="Releases">
  </a>
</p>

<p align="center">
  <a href="#与上游-new-api-的差异">与上游差异</a> |
  <a href="#终端与门禁实测展示">实测展示</a> |
  <a href="#快速开始与本地验证">快速开始与验证</a> |
  <a href="#核心能力与协议接口">核心能力</a> |
  <a href="#存储与配置">存储与配置</a> |
  <a href="#仓库结构">仓库结构</a> |
  <a href="#开源边界上游署名与许可证">开源边界与许可证</a>
</p>

</div>

---

**OmniMux Gateway** 是 OmniMux 的开源网关与 CLI 核心仓库，后端采用 Go（Gin + GORM），内置 React 19 Web 控制台。它将多厂商大语言模型、图像、视频、音频及异步任务服务收敛为统一接口，并将用户鉴权、令牌隔离、模型能力契约与计费核算固化为可验证的源码与 CI 门禁。

<a id="与上游-new-api-的差异"></a>

## 与上游 `new-api` 的关系与差异

本仓库明确声明派生自 [QuantumNous/new-api](https://github.com/QuantumNous/new-api)（基于 `v1.0.0-rc.44`，在其之上累计 **277+ 个独立工程提交**），完整保留协议兼容能力与 AGPLv3 上游署名义务。

| 模块 | 上游 `new-api`（`v1.0.0-rc.44`） | OmniMux Fork 核心增量 | 源码与验证入口 |
| --- | --- | --- | --- |
| **零泄露 Agent RPC CLI** | 仅提供 Web 控制台与 HTTP API | 用户级 [`@omnimux/cli`](https://www.npmjs.com/package/@omnimux/cli)（`0.5.3`）：固定 `contract_version: 1` JSON 信封与分类退出码，`sk-` 密钥硬性禁止输出到 stdout/stderr | [`cli/`](./cli/)、[`ERROR_CONTRACT.md`](./cli/docs/ERROR_CONTRACT.md)、[`no-admin.test.js`](./cli/test/no-admin.test.js) |
| **带引文出处的模型能力契约** | 数据库定价与模型元数据，无机器校验的厂商原文引文 | **137 份落盘 JSON 契约**并编译为 `contracts.json`：其中 **98 份生成式模型契约**（`llm` 49、`video` 25、`image` 16、`audio` 8；79 份 `documented`、19 份 `partial`）均带官方原文引述与核验日期；另有 **39 份仓内源码自证 `family: "data"` 契约**（1 份 `documented`、38 份 `partial`） | [`docs/model-governance/`](./docs/model-governance/)、[`modelcontracts/`](./modelcontracts/)、[`claude-opus-4-6.json`](./docs/model-governance/specs/claude-opus-4-6.json) |
| **JS 异步任务插件** | 上游 `moejs` JS 任务插件运行时（[Task Plugin API v1](./docs/plugin-api/v1.md)） | 在继承运行时基础上新增与扩展插件，包括 [`x-tweet-writer`](./plugins/tasks/x-tweet-writer/plugin.js)（原生幂等）、[`typesafe`](./plugins/tasks/typesafe/plugin.js) 及扩展的多媒体异步插件（`sora`、`kling`、`vidu`、`doubao`、`google`、`vertex-ai`、`alibaba`） | [`plugins/tasks/`](./plugins/tasks/)、[`docs/plugin-api/v1.md`](./docs/plugin-api/v1.md) |
| **计费与 CI 工程门禁** | 基础 Go / 前端 CI | 溢出校验额度换算与饱和保护、CLI 安装脚本一致性门禁、`model-contract-gate`（投影一致性 + 数值溯源 + 公开卫生检查）及增量 `gitleaks` 扫描 | [`.github/workflows/ci.yml`](./.github/workflows/ci.yml)、[`AGENTS.md`](./AGENTS.md) |

### 关键工程设计

1. **零泄露 Agent CLI（`@omnimux/cli`）**
   - 面向 AI Coding Agent 设计：可查询公开价格、管理额度并把 API Key 注入配置文件或子进程，但 Agent 终端输出永远拿不到明文 `sk-` 密钥。
   - `omnimux tokens` 与 `tokens create` 全程脱敏；`tokens copy` 通过管道直接写入剪贴板；`tokens apply <id> <file>` 原子替换配置文件中的 `__OMNIMUX_TOKEN_<id>__` 占位符；`tokens exec <id> -- <cmd...>` 在内存中按命令参数（`argv`）替换 `__OMNIMUX_TOKEN_<id>__` 占位符（不经过 shell 拼接），并二次脱敏子进程 stdout/stderr。
   - `access_token` 独立存于 `~/.config/omnimux/secrets.json`（权限 `0600`），不混入 `config.json`。
   - [`cli/test/no-admin.test.js`](./cli/test/no-admin.test.js) 在测试阶段静态拦截任何管理员路由前缀进入 CLI。
2. **带引文出处的模型能力契约**
   - 生成式模型的所有能力上限（上下文窗口、最大输出、参考图张数、时长、分辨率、MIME 类型）全部落盘于 [`docs/model-governance/specs/<model_id>.json`](./docs/model-governance/specs/)，每条数值限制附带 `sources[]`（官方 URL、原文引述、核验日期）。
   - 严格区分两种 `null`：**厂商未公布**（写入 `unknowns[]`）与**官方明确无上限**（写入 `notes`、不进 `unknowns[]`），禁止猜测填空。
   - 通过 `go run ./modelcontracts/gen` 编译至 [`modelcontracts/contracts.json`](./modelcontracts/contracts.json)，并由 CI 中的 `GOWORK=off go test ./modelcontracts`、`scripts/ops/check-spec-traceability.mjs`、`scripts/ops/check-spec-hygiene.mjs` 与 `contract-render-parity.test.ts` 强制守卫（本地可通过 `make model-contract-check` 一键运行）。

<a id="终端与门禁实测展示"></a>

## 终端与门禁实测展示

以下展示取自本仓库真实命令行与 CI 门禁执行结果（`bun cli/src/bin.js schema tokens.exec --pretty`、`cli` 安全测试、`go test ./modelcontracts` 及契约可溯源与公开卫生检查），点击图片可查看大图。

| 零泄露 Agent RPC CLI（`@omnimux/cli@0.5.3`） | 模型能力契约与 CI 门禁（`137` 份规格） |
| --- | --- |
| [![CLI Agent RPC schema 与零泄露令牌测试输出](./assets/previews/cli-zero-leak-demo.svg)](./assets/previews/cli-zero-leak-demo.svg) | [![模型能力契约测试、可溯源性、卫生检查与 Claude Opus 4.6 引文节选](./assets/previews/model-contracts-gate.svg)](./assets/previews/model-contracts-gate.svg) |

<a id="快速开始与本地验证"></a>

## 快速开始与本地验证

### 路径 1：免部署直接体验 `@omnimux/cli`

通过 npm 安装完整包（附带可选 Agent skills，需 Node >= 18 或 Bun）：

```bash
npm install -g @omnimux/cli
omnimux pricing --pretty      # 公开模型价目表，无需登录或令牌
omnimux schema                # 查看 Agent RPC 命令 Schema
```

或安装独立单文件二进制（macOS / Linux，不包含可选 Agent skills）：

```bash
curl -fsSL https://omnimux.ai/install.sh | bash
```

- **默认指向实例**：默认连接 `https://omnimux.ai`；接入自托管实例可通过 `--base-url <url>`、`OMNIMUX_BASE_URL` 或 `omnimux config set base_url <url>` 覆盖。
- **自动更新说明**：常规命令（非 `--dry-run`、`--version`、`update`/`upgrade` 或源码直接运行场景）在执行命令前每 24 小时最多检查并执行一次自更新（网络超时 5 秒；更新提示附带在 `stdout` JSON 信封的 `meta.notices.update` 中，可通过 `OMNIMUX_NO_UPDATE_NOTIFIER=1` 关闭提示）。可通过 `omnimux config set auto_update false`、`export OMNIMUX_AUTO_UPDATE=0` 或单次参数 `--no-auto-update` 禁用自动更新。完整用法见 [`cli/README.md`](./cli/README.md)。

### 路径 2：使用 Docker Compose 从源码自托管网关

仓库根目录 [`docker-compose.yml`](./docker-compose.yml) 默认从本仓 [`Dockerfile`](./Dockerfile) 本地构建 `omnimux-gateway`（同时支持 `linux/amd64` 与 `linux/arm64`），并编排 PostgreSQL 与 Redis（内附 MySQL 与独立 ClickHouse 日志库示例）。

```bash
git clone https://github.com/omnimux-ai/omnimux-gateway.git
cd omnimux-gateway
```

启动前请先修改 [`docker-compose.yml`](./docker-compose.yml) 中的数据库/Redis 示例密码，并设置持久化随机 `SESSION_SECRET`（可用 `openssl rand -hex 32` 生成）。HTTPS 访问控制台时需开启 `SESSION_COOKIE_SECURE=true` 并配置精确的 `SESSION_COOKIE_TRUSTED_URL`。

```bash
docker compose up --build -d
docker compose logs -f omnimux-gateway
```

访问 `http://localhost:7001` 完成初始化引导、配置渠道并创建 API Key 后验证接口：

```bash
curl --fail-with-body http://localhost:7001/v1/models \
  -H "Authorization: Bearer ${OMNIMUX_API_KEY}"
```

#### 本地源码直接编译运行

需先构建前端产物（嵌入 Go 二进制 `web/dist`）：

```bash
cd web
bun install --frozen-lockfile
bun run build
cd ..
go run .
```

如需同时启动前端开发服务器（代理 API 至本地 `3000` 端口）：

```bash
cd web
bun run dev -- --port 5173
```

### 路径 3：本地运行核心校验门禁

可在本地直接验证 CLI 安全测试与模型能力契约门禁（契约渲染一致性测试需先安装前端依赖）：

```bash
cd cli && bun test
cd ../web && bun install --frozen-lockfile
cd .. && make model-contract-check
```

<a id="核心能力与协议接口"></a>

## 核心能力与协议接口

| 协议接口 | 常用端点 | 说明 |
| --- | --- | --- |
| OpenAI Chat / Responses | `POST /v1/chat/completions`、`POST /v1/responses` | 支持流式输出、工具调用、推理与多模态输入 |
| Anthropic Messages | `POST /v1/messages` | 通过 [RelayKit](./relaykit/README.md) 支撑跨协议互转 |
| Gemini | `POST /v1beta/models/{model}:generateContent`、`POST /v1beta/models/{model}:streamGenerateContent` | 原生与多渠道模型路由 |
| Realtime / Responses WebSocket | `GET /v1/realtime`、`GET /v1/responses` | WebSocket 升级转发（需上游与渠道支持） |
| 图像与音频 | `/v1/images/generations`、`/v1/images/edits`、`/v1/audio/speech`、`/v1/audio/transcriptions`、`/v1/audio/translations` | 同步与任务化适配器 |
| Embeddings 与 Rerank | `POST /v1/embeddings`、`POST /v1/rerank` | 多厂商统一路由 |
| JS 异步任务插件 | `POST /v1/tasks/{pluginKey}`、`GET /v1/tasks/{taskId}` | 基于 `moejs` 的可扩展异步任务体系 |

- **路由与高可用**：模型映射、渠道优先级与权重、失败重试、渠道亲和性及多上游密钥轮询。
- **用量与计费**：额度预扣与结算、阶梯表达式计费、缓存核算及失败任务退款追踪。
- **访问控制**：用户与分组管理、Casbin 细粒度权限、API Key 权限限制、OAuth/OIDC、Passkey（WebAuthn）、TOTP 双因素认证与会话管理。

<a id="存储与配置"></a>

## 存储与配置

| 组件 | 支持选项 |
| --- | --- |
| 主数据库 | SQLite（未配置 `SQL_DSN` 时默认启用）、MySQL >= 5.7.8、PostgreSQL >= 9.6 |
| 独立日志库 | 通过 `LOG_SQL_DSN` 配置，支持 PostgreSQL、MySQL 或 ClickHouse |
| 缓存层 | 可选 Redis（`REDIS_CONN_STRING`）加内存缓存（多节点共享限流与会话必须启用 Redis） |

| 关键环境变量 | 用途说明 |
| --- | --- |
| `SQL_DSN` | 主数据库连接串；留空则使用本地 SQLite |
| `LOG_SQL_DSN` | 可选的独立日志库连接串 |
| `REDIS_CONN_STRING` | Redis 连接串 |
| `SESSION_SECRET` | 会话加密密钥（多节点须保持一致） |
| `CRYPTO_SECRET` | 默认回退 `SESSION_SECRET`；共享 Redis 的节点须一致 |
| `SESSION_COOKIE_SECURE` | HTTPS 环境下设为 `true`，开启 Secure Cookie 与严格 Origin 校验 |
| `SESSION_COOKIE_TRUSTED_URL` | `SESSION_COOKIE_SECURE=true` 时必填，逗号分隔精确 HTTPS Origin |
| `TRUSTED_PROXIES` | 可信反向代理 IP/CIDR 列表或 `none` |

完整变量与多节点会话说明见 [`./.env.example`](./.env.example) 与 [`./docs/authentication.md`](./docs/authentication.md)。

### 公共素材目录

通过 `GET /api/assets/v1/catalog`、`items`、`items/:id` 和 `collections` 查看目录、检索、详情和精选。桌面端可用 `snapshot?surface=desktop` 缓存完整的可见目录。翻页带上首屏的 `version`，收到 HTTP 409 后从第一页重新查询。保存素材的 `asset_id`、`revision`、`variant` 和用途 `usage`，使用前调用 `POST /api/assets/v1/resolve`。公开目录的 `surface` 只控制展示范围，不授予私有数据访问权限。

随机浏览时，打开素材库生成一次 `shuffle_seed`，传给 `GET /api/assets/v1/items`。值由 1–64 个英文字母、数字、下划线或连字符组成，重复传参或格式错误返回 HTTP 400。翻页时沿用相同的种子、版本、筛选条件和每页条数。省略种子、搜索词 `q` 非空或指定精选集合 `collection` 时保持原顺序。 App 服饰浏览（`surface=app&usage=costume`）携带种子且没有搜索词或精选集合时，目录可给指定服饰增加权重。`facets.app_browse_weight` 为字符串 `"3"` 的服饰每次抽取的权重是普通款的三倍，更有机会在随机结果中靠前出现。每件服饰最多出现一次，仍须满足筛选条件。 该权重只参与排序，不作为分类筛选或关键词匹配的依据。

目录通过 `markets` 返回可见的语言分组。列表可传 `market=cn` 或 `market=non-cn`。App 视图（`surface=app`）只返回明确入选中文组且获准在 App 展示的素材，精选、套装和变体解析都遵守该范围。未标记的历史包按 `non-cn` 处理，App 视图为空。翻译标题和设备位置不会改变选品。

默认使用原有参考模板包。启用托管模式时，先将 `asset-catalog/v1/releases/<sha256>.json` 写入已配置的对象存储，首次发布须另建独立撤销清单 `asset-catalog/v1/revocations.json`，初值为 `{"schema":1,"revoked":[],"sources":[]}`，再原子更新 `asset-catalog/v1/active.json`。指针包含当前哈希 `version`、从新到旧的历史哈希 `history` 和累计撤销的 ID 列表 `revoked`。设置 `ASSET_CATALOG_ENABLED=true`，其他可信 HTTPS 媒体来源通过 `ASSET_CATALOG_MEDIA_ORIGINS` 以逗号分隔。共用模板 CDN 时，公共媒体使用 `/reference-templates/` 或 `/asset-catalog/` 前缀。其他公共路径使用单独核准的媒体来源。首次加载需要有效快照，之后每分钟检查一次，普通更新失败继续使用上一个有效版本。新增撤销记录的关联快照无法核验时，暂停托管目录读取，直至能够核验撤销范围。指针和撤销清单各限 1 MiB，快照单份限 64 MiB。冷启动测试应计入历史快照的加载成本。历史引用依赖保留的快照和不可变媒体。撤销时，先在独立清单中写入 ID，并将当前与历史快照哈希写入非空数组 `sources`，再更新指针。后续发布继续追加哈希。即使旧指针缺失部分历史，仍能据此拒绝旧别名和媒体地址。仅存在于撤销清单中的快照不会开放访问。回滚须保留独立清单与全部撤销记录，已撤销的 CDN 文件须单独停止分发。原有 `/api/reference-templates` 继续返回兼容的 Web 模板。

### 作品描述接口

App 打开已完成视频时，可用已登录账号请求 **GET** `/api/influencer/v1/tasks/:task_id/caption`。响应只包含 `data.can_generate`。抖音和小红书的官方模板须有可核验的原帖文字，或该作品已保存来自此类原文的稿件。缺少原文、个人上传或关联不明确的作品不可生成。查询无需调用模型。

用户主动生成时，向同一路径发 **POST**，传入 `request_id` 和可选的 `previous_revision`，得到 `data.caption` 与 `data.revision`。不传版本时恢复首稿，无稿时生成。换稿使用新的请求编号及当前显示的版本。重放请求不会重复调用模型。版本过期或已有生成处理时返回 HTTP 409。作品不符合条件时返回 HTTP 422。现有任务响应和公开模板目录均不包含原文。启用改写需完成服务端配置。

<a id="仓库结构"></a>

## 仓库结构

| 目录 | 职责说明 |
| --- | --- |
| [`cli/`](./cli/) | `@omnimux/cli` Agent RPC CLI、密钥零泄露工具与内置 Agent Skills |
| [`docs/model-governance/`](./docs/model-governance/) | 模型能力契约档案（`specs/*.json`）与 [`CONTRACT.md`](./docs/model-governance/CONTRACT.md) |
| [`modelcontracts/`](./modelcontracts/) | Go 契约生成器与编译产物 [`contracts.json`](./modelcontracts/contracts.json) |
| [`plugins/tasks/`](./plugins/tasks/) | JavaScript 异步任务插件（[`Task Plugin API v1`](./docs/plugin-api/v1.md)） |
| [`router/`](./router/)、[`middleware/`](./middleware/)、[`controller/`](./controller/) | Gin HTTP 路由、鉴权与权限检查、管理与转发控制器 |
| [`relay/`](./relay/)、[`service/`](./service/)、[`model/`](./model/) | 上游渠道适配、计费结算逻辑与 GORM 数据层 |
| [`relaykit/`](./relaykit/README.md) | 可独立构建的协议转换 Go 子模块（`GOWORK=off go build ./...`） |
| [`tokenkit/`](./tokenkit/README.md) | 可独立构建的 Token 计算 Go 子模块（`GOWORK=off go build ./...`） |
| [`web/`](./web/AGENTS.md) | React 19 + TypeScript + Rsbuild + Tailwind CSS 4 Web 控制台与官网页面 |
| [`electron/`](./electron/README.md) | Electron 桌面端打包壳层 |

参与贡献前请阅读 [`AGENTS.md`](./AGENTS.md)。问题反馈与需求建议请提交至 [omnimux-ai/omnimux-gateway/issues](https://github.com/omnimux-ai/omnimux-gateway/issues)；安全漏洞请通过 [GitHub Security Advisories](./.github/SECURITY.md) 私密上报。

<a id="开源边界上游署名与许可证"></a>

## 开源边界、上游署名与许可证

- **开源范围**：仅 `omnimux-ai/omnimux-gateway` 与 `omnimux-ai/omnimux-client` 两个公开仓库的源码基于 [GNU Affero General Public License v3.0（AGPL-3.0）](./LICENSE) 开源。托管服务（`omnimux.ai`）的生产配置、渠道凭据、定价账本与运维脚本不开源。
- **上游署名义务（AGPLv3 Section 7）**：
  - 本项目基于 QuantumNous 与贡献者维护的 [New API](https://github.com/QuantumNous/new-api)（AGPL-3.0）开发，后者派生自 [One API](https://github.com/songquanpeng/one-api)（MIT 协议）。
  - 适用 AGPLv3 第 7 条附加条款：修改版本必须在适当法律声明及用户界面显著的关于、法律、页脚或署名位置保留声明 `"Frontend design and development by New API contributors."`，并保留指向 `https://github.com/QuantumNous/new-api` 的可见链接。
- **完整法律声明**：请查阅 [`./LICENSE`](./LICENSE)、[`./NOTICE`](./NOTICE) 与 [`./THIRD-PARTY-LICENSES.md`](./THIRD-PARTY-LICENSES.md)。
