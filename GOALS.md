# Project Goals

本项目公开仓的工程与可公开运行态成功标准，按优先级排列。每个目标均包含指标、实测基线、目标值、护栏与可复现测量方法；当目标发生冲突时，按本文件顺序取舍。

## Project goals

### G1 — 公开多模态中继与异步任务稳定交付

- **Metric:** 线上公开性能汇总接口的 7 天全量模型综合成功率（%）与视频模态单模型达标率
- **Baseline:** 7 天全量 93.70%（30 个活跃模型，平均耗时 196.3s），视频 12 个活跃模型中 6/12 达 100%（非加权均值成功率 84.80%、非加权平均耗时 287.7s）；30 天全量 79.34%（47 个活跃模型）；24 小时 85.00%（10 个活跃模型）（measured 2026-12-31，基线提交 `430f53dd0`）
- **Target:** 2027-03-31 前 7 天全量综合成功率 >= 97.0%，全部在售核心视频模型单模型 7 天成功率 >= 95.0%，且 0 个活跃模型连续 24 小时维持 0% 成功率未处置
- **Guardrail:** 视频任务非加权平均耗时不超过基线 15%（287.7s × 1.15 ≈ 330.9s，取上限 <= 330s），失败任务 100% 走原生释放/退款路径，禁止通过隐藏失败样本提高成功率
- **Method:** 请求 `GET https://omnimux.ai/api/perf-metrics/summary?hours=168` 并关联 `modelcontracts/contracts.json` 按模态聚合；本地运行 `GOWORK=off go test -trimpath ./plugins/...` 与 `relaykit/`、`tokenkit/` 各自 `GOWORK=off go test -trimpath ./...`

### G2 — 可核验模型能力契约与公开目录一致性

- **Metric:** 线上公开 `/api/pricing` 模型契约覆盖率（%）、核心生成四模态 `live` 契约 `documented` 比例（%）及视频与图像 `unknowns` 数量
- **Baseline:** 仓内 161 份契约（`live` 145、`stub` 14、`unavailable` 2），541 条数值限制 0 无溯源、0 卫生违规；线上公开 `/api/pricing` 90 个模型覆盖率 100%（90/90）；全部 `live` 契约 `documented` 比例 55.2%（80/145），核心生成四模态（`llm`/`video`/`image`/`audio`）为 74.5%（79/106），视频与图像合计 133 项 `unknowns`（measured 2026-12-31，基线提交 `430f53dd0`）
- **Target:** 2027-03-31 前保持公开 `/api/pricing` 契约覆盖率 100%，核心生成四模态 `live` 契约 `documented` 比例 >= 90%，视频与图像 `unknowns` 压减 >= 40%（<= 79 项，压减 54/133 = 40.6%）
- **Guardrail:** `node scripts/ops/check-spec-traceability.mjs` 保持 0 无溯源数值限制，`node scripts/ops/check-spec-hygiene.mjs` 保持 0 违规，严禁编造厂商未公布的数值限制
- **Method:** 在仓根目录执行 `GOWORK=off go test -trimpath ./modelcontracts && node scripts/ops/check-spec-traceability.mjs && node scripts/ops/check-spec-hygiene.mjs && node scripts/ops/check-cn-model-naming.mjs`，按 `docs/model-governance/specs/*.json` 与 `modelcontracts/contracts.json`（`execution_status == "live"`）联表统计 `documented` 与 `unknowns`，并比对 `GET https://omnimux.ai/api/pricing` 与 `contracts.json`

### G3 — 零泄露 Agent 接入与高频交付工程质量

- **Metric:** `@omnimux/cli` 全量单测跨环境通过率、CI `merge_group` 剔除取消后通过率与 P90 耗时、近 30 天缺陷修复比 `fix/(feat+fix)`
- **Baseline:** `@omnimux/cli@0.9.3` 安全测试 `mask.test.js` 与 `no-admin.test.js` 为 13/13 通过，全量 `bun test` 为 291 通过 / 3 跳过 / 2 失败（1 项并发 5s 超时、1 项受宿主环境变量影响）；MCP 14 工具单测通过；近 100 次 CI `merge_group` 通过率 95.5%（P50 9.7m / P90 19.1m），`pull_request` 通过率 89.4%（P50 9.1m / P90 25.6m）；近 30 天非合并提交 506 次中 `fix` 268、`feat` 151，修复比 64.0%（measured 2026-12-31，基线提交 `430f53dd0`）
- **Target:** 2027-03-31 前 `@omnimux/cli` 全量单测在任意宿主环境下 0 失败，`merge_group` 通过率 >= 98% 且 P90 <= 14 分钟，`pull_request` 通过率 >= 93%，近 30 天 `fix/(feat+fix)` <= 45%
- **Guardrail:** `mask.test.js`、`no-admin.test.js`、`check-public-boundary.mjs`、`check-supplier-names.mjs` 均保持 0 失败/0 泄漏，禁止靠删减或跳过必跑测试套件缩短 CI 耗时
- **Method:** 执行 `cd cli && bun test`、`GOWORK=off go test -trimpath ./mcpserver/... ./pkg/billingexpr/... ./oauth2as/...`、`gh run list --workflow ci.yml --limit 100`、`git log --since="30 days ago" --no-merges`、`node scripts/ops/check-public-boundary.mjs`、`node scripts/ops/check-supplier-names.mjs`

## Subsystem goals

### 多模态中继与异步任务引擎 → serves G1

- **Metric:** 47 个渠道适配器目录（`relay/channel/` 非 `task` 子目录 40 个 + `relay/channel/task/` 非 `taskcommon` 子目录 7 个）与 15 个 JS 异步任务插件的 7 天视频模态达标数及独立子模块测试通过率
- **Baseline:** 7 天视频 12 个活跃模型中 6/12 达 100%（非加权均值成功率 84.80%、非加权平均耗时 287.7s）；`plugins` Go 测试 3.58s 通过，`relaykit` 与 `tokenkit` 独立模块测试全部通过（measured 2026-12-31）
- **Target:** 2027-03-31 前全部在售核心视频模型 7 天成功率 >= 95.0%，并保持 `relaykit`、`tokenkit`、`plugins` 测试 100% 通过
- **Guardrail:** `relaykit/` 与 `tokenkit/` 必须脱离根模块独立通过 `GOWORK=off go build ./...`，视频平均耗时 <= 330s
- **Method:** `GET https://omnimux.ai/api/perf-metrics/summary?hours=168` 关联契约模态；`GOWORK=off go test -trimpath ./plugins/...`；分别进入 `relaykit/` 与 `tokenkit/` 执行 `GOWORK=off go test -trimpath ./...`

### 计费表达式与额度安全层 → serves G1

- **Metric:** 计费表达式测试通过率与额度换算/预扣饱和安全回归失败数
- **Baseline:** `pkg/billingexpr` 单测 0.59s 通过，`pkg/perf_metrics` 单测 0.67s 通过，已启用 Checked 换算与饱和 fail-closed 机制（measured 2026-12-31）
- **Target:** 2027-03-31 前保持计费回归失败数 = 0，所有新增计费或任务结算路径 100% 附表驱动回归测试
- **Guardrail:** 严禁出现负扣费、静默跳过饱和保护或新增一次性旁路账本表
- **Method:** `GOWORK=off go test -trimpath ./pkg/billingexpr/... ./pkg/perf_metrics/...` 并结合 `AGENTS.md` 计费规则检查 diff

### 模型能力契约与合规目录 → serves G2

- **Metric:** 仓内模型契约溯源违规数、卫生违规数、国内命名映射校验结果及核心生成四模态 `documented` 比例
- **Baseline:** 161 份契约、541 条数值限制 0 无溯源、卫生检查 0 违规；68 条海外映射与 161 份契约通过国内命名校验；核心生成四模态 `live` `documented` 为 74.5%（79/106），视频+图像 `unknowns` 为 133 项（measured 2026-12-31，基线提交 `430f53dd0`）
- **Target:** 2027-03-31 前核心生成四模态 `live` `documented` 比例 >= 90%，视频+图像 `unknowns` <= 79 项（压减 >= 40%）
- **Guardrail:** 溯源门禁、卫生门禁与国内命名门禁均保持 0 违规，禁止用无出处数字替代 `null`
- **Method:** `GOWORK=off go test -trimpath ./modelcontracts && node scripts/ops/check-spec-traceability.mjs && node scripts/ops/check-spec-hygiene.mjs && node scripts/ops/check-cn-model-naming.mjs`，并按 `docs/model-governance/specs/*.json` 与 `modelcontracts/contracts.json`（`execution_status == "live"`）联表汇总 `documented` 与 `unknowns`

### 内容电商与角色工作台接口 → serves G1

- **Metric:** 公共素材目录、灵感服务与 TikTok 官方直连草稿接口可用状态，以及队列派发阶段余额不足 403 被模糊掩盖的失败数
- **Baseline:** 线上 `/api/assets/v1/items` 在线 5,248 条素材，`/api/inspiration/v1/status` 返回 `configured`/`enabled`/`gateway_ready` 为真，`/api/social/v1/status` 显示 TikTok 官方直连 `draft_only` 就绪；服务端 4 类里程碑事件（常量定义于 `pkg/analytics/analytics.go`，`sign_up_success` 位于 `controller/signup_analytics.go`，`first_video_start`/`first_video_success` 位于 `service/analytics_events.go`，`topup_paid` 位于 `model/topup_analytics.go`）已接线；队列派发期余额不足 403 被掩盖为通用失败文案的历史发生次数在公开仓无实时计数（measured 2026-12-31）
- **Target:** 2027-03-31 前保持三大公开状态入口 100% 正常响应，并在回归测试中验证队列派发期余额不足 403 明确透传而非掩盖为通用失败文案（0 处误掩盖用例失败）
- **Guardrail:** 新增用户或嵌入式接口必须同步登记 `accessTokenRouteRules` 与 `desktopEmbedAllowedRoutes`；TikTok 公开直发保持默认关闭直到合规审核通过
- **Method:** 请求 `GET https://omnimux.ai/api/assets/v1/items?limit=1`、`GET https://omnimux.ai/api/inspiration/v1/status`、`GET https://omnimux.ai/api/social/v1/status`，并核对上述 4 处事件接线文件及工作台队列 403 透传回归测试

### 零泄露 CLI 与 MCP Server → serves G3

- **Metric:** `@omnimux/cli` 全量测试通过数、密钥脱敏/禁管理端路由门禁结果及 MCP 14 工具单测结果
- **Baseline:** `@omnimux/cli@0.9.3`（31 个命令文件）的 `mask.test.js` 与 `no-admin.test.js` 13/13 通过；全量 `bun test` 为 291 通过 / 3 跳过 / 2 失败（1 项并发 5s 超时、1 项受宿主 `OMNIMUX_SKILL_SOURCE` 干扰）；`mcpserver` 14 个工具单测 2.69s 通过（measured 2026-12-31）
- **Target:** 2027-03-31 前 CLI 全量单测在不清空宿主环境变量下达到 0 失败，`mcpserver` 单测保持 0 失败
- **Guardrail:** 严禁任何 `sk-` 明文令牌泄露到 stdout/stderr，严禁管理端路由前缀进入 CLI，MCP 计费守卫保持 100% 拦截越权/超额调用
- **Method:** `cd cli && bun test`、`cd cli && bun test test/no-admin.test.js test/mask.test.js`、`GOWORK=off go test -trimpath ./mcpserver/...`

### Web 前端工程与多语言控制台 → serves G3

- **Metric:** TypeScript 类型检查错误数、Lint 警告/错误数、7 语言 i18n 覆盖缺口数及本地构建产物 JS/CSS 体积
- **Baseline:** `tsgo -b` 0 错误；`oxlint` 扫描 2,083 个文件 0 警告 0 错误（10.7s）；`i18n:check` 扫描 1,661 个文件覆盖 10,193 条文案 0 缺口；前端 CI 追踪 370 个测试文件；本地 `web/dist` 共 108 MB（其中 2,024 个 JS/CSS 文件合计 68.66 MB）（measured 2026-12-31）
- **Target:** 2027-03-31 前持续保持类型检查 0 错、Lint 0 警 0 错、7 语言 0 缺口，并对新增产物建立体积基线约束，避免无感知膨胀
- **Guardrail:** 任何前端改动不得削弱既有 UI 设计规范门禁或破坏 7 语言翻译完整性
- **Method:** `cd web && bun run typecheck && bun run lint && bun run i18n:check`，并统计 `web/dist` 文件体积分布

### 认证安全、公开边界与 CI 交付底座 → serves G3

- **Metric:** `merge_group` 与 `pull_request` 剔除取消后通过率、`merge_group` P90 耗时、近 50 个 PR 合入耗时及公开边界/供应商词门禁结果
- **Baseline:** `oauth2as` 单测 1.64s 通过；供应商词扫描 707 文件 0 违规；公开仓边界扫描通过；近 100 次 CI `merge_group` 通过率 95.5%（P50 9.7m / P90 19.1m），`pull_request` 通过率 89.4%（P50 9.1m / P90 25.6m）；近 50 个合并 PR 中位合入 0.45h（P90 1.40h）；近 30 天修复比 64.0%（measured 2026-12-31）
- **Target:** 2027-03-31 前 `merge_group` 通过率 >= 98% 且 P90 <= 14 分钟，`pull_request` 通过率 >= 93%，近 30 天 `fix/(feat+fix)` <= 45%
- **Guardrail:** 公开仓边界扫描、供应商词扫描、认证安全回归与 `gitleaks` 增量检查保持 0 违规/0 失败
- **Method:** `GOWORK=off go test -trimpath ./oauth2as/...`、`node scripts/ops/check-public-boundary.mjs`、`node scripts/ops/check-supplier-names.mjs`、`gh run list --workflow ci.yml --limit 100`、`gh pr list --state merged --limit 50`、`git log --since="30 days ago" --no-merges`

## Met goals

- (none yet — established 2026-12-31)

## 公开仓当前无法直接测量的盲区

- 按请求量加权的各模态真实 P95/P99 时延与错误原因拆分：公开性能汇总接口已做隐私硬化，隐藏 `request_count` 与上游/参数/余额等细粒度错误分类，当前模态级均值仅支持未加权统计。
- MySQL 与 PostgreSQL 真实引擎兼容覆盖率：CI 当前仅运行 SQLite，不包含 MySQL 或 PostgreSQL 容器矩阵，相关变更须在本地实测或明确标注未验证。
- 管理员级 `GET /api/option/catalog_health` 跨层漂移快照、`@omnimux/cli` 与 `/api/mcp` 按工具维度的线上调用成功率、以及终端用户真实加载性能（CrUX）当前无法通过公开仓库或免密接口直接采集。
