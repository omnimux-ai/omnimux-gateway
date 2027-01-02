# Design Principles

本项目在公开仓库范围内的长期决策原则，按优先级从高到低排列。两条原则冲突时，编号靠前的原则优先。Agent 在提出权衡方案前应先读取本文件；原则变更须经人工确认。

## P1 — 计费与鉴权正确性高于交付速度

**Rule:** 当加快上线速度与计费不变量（禁止负扣费、溢出校验额度换算、预扣饱和 fail-closed）或 OWASP 服务端鉴权与零泄露边界冲突时，选择保证正确性，拒绝绕过或临时止血补丁。
**Because:** 计费差错、越权访问和凭证泄漏属于难以事后挽回的高代价事故，而多花时间补齐契约与回归测试的成本可控且可逆。
**Example:** 新增收费接口或异步任务插件时，必须先复用原生预扣结算与退款原语，并同步登记 `accessTokenRouteRules`、`desktopEmbedAllowedRoutes` 且通过安全与脱敏测试后才允许合入。

## P2 — 可溯源模型契约高于推测性参数承诺

**Rule:** 当尽快发布模型与拥有可核验的官方原文引文冲突时，选择如实声明已核验范围，并将未确认项写入 `unknowns[]` 或标记 `partial` 与 `line_restricted`，绝不猜测填空。
**Because:** 编造上下文窗口、参考图数量、时长或分辨率会让下游客户端放行无效请求，并在运行时触发难以归因的上游报错。
**Example:** 模型规格中厂商未公布的限制保持 `null` 并录入 `unknowns[]`，在 `live` 上架前通过 `node scripts/ops/check-spec-traceability.mjs` 与 `node scripts/ops/check-spec-hygiene.mjs` 校验。

## P3 — 公开仓边界与密钥零泄露高于排障便利

**Rule:** 当调试日志、文档引用或排障便利性与 AGPL-3.0 公开仓卫生或凭据隔离冲突时，选择严格隔离，严禁在受跟踪文件、提交说明、PR 正文或 CLI 标准输出/错误输出中保留密钥、本机绝对路径或非公开运维信息。
**Because:** 公开仓库的提交历史长期可见，敏感信息或非公开边界一旦入库便难以撤回，且终端输出会被 Agent 直接读取。
**Example:** `@omnimux/cli` 对所有输出执行 `sk-` 令牌脱敏，仅通过 `tokens copy`、`tokens apply` 或 `tokens exec` 等安全方式传递或注入密钥，并由 `cli/test/no-admin.test.js` 静态拦截管理端路由前缀。

## P4 — 多库兼容与模块独立性高于单引擎捷径

**Rule:** 当利用 SQLite/MySQL/PostgreSQL 单方言特性或跨模块隐式引用冲突于三库兼容或独立模块构建（`relaykit/`、`tokenkit/`、`services/inspiration/`）时，选择可移植写法与清晰模块边界。
**Because:** 本网关主库同时支持 SQLite、MySQL 与 PostgreSQL，独立子模块必须脱离根模块配置仍可单独编译和测试，隐式耦合会在特定部署环境静默失效。
**Example:** 标准行锁统一使用 `lockForUpdate(tx)` 替代硬编码方言锁选项，改动 `relaykit/` 或 `tokenkit/` 后在其目录内实跑 `GOWORK=off go build ./...` 验证独立可构建性。

## P5 — 复用既有原语与配置驱动高于一次性扩展

**Rule:** 当新增临时账本表、重复 UI 组件或硬编码供应商分支冲突于复用既有原语（`SettleBilling`、`RefundTaskQuota`、共享 `web/src/components/` 与分组配置）时，选择复用既有原语与最小化 `fork:` 增量。
**Because:** 重复实现会分裂业务真源、放大同步与修复成本，并提高后续跟进上游变更的冲突率。
**Example:** 公开档位通过 Groups 与 `GroupRatio` 表达，而不是为单个模型或能力新增第二套计费单位或独立钱包账本表。

## P6 — 可复现运行证据高于主观推断

**Rule:** 当凭经验判断或静默降级兜底冲突于带护栏的可复现命令、测试与运行态证据时，选择以可证伪证据判定结果，并保留上下文原样暴露错误而非吞错回退。
**Because:** 没有基线和复现方法的结论无法被后续人和 Agent 核验，静默回退会把真实故障掩盖为偶发异常并拖高长期修复占比。
**Example:** PR 合入前附带真实执行命令与输出摘要，并在上游响应脱敏覆盖前先保留原始超时和错误分类以便重试与换线逻辑准确决策。

## Changelog

- 2026-12-31 — 建立首批 6 条公开仓工程设计原则（基于提交 `430f53dd0` 及 `origin/main` 现有架构与门禁提炼）。
