# Active Incident Ledger (omnimux-gateway)

改动源码或评审 PR 前先读本页活跃条目。本页只留可公开的工程反模式与正反例，**严禁写入密钥、内部地址、本机绝对路径、供应商名称或未公开信息**。

- **预算**：活跃账本硬上限 `200 行 / 16 KB`（由 `scripts/ops/check-pr-body.test.mjs` 在 CI 强制校验）。逐日复盘流水留在 PR 正文或提交说明，不写入本页。
- **代谢**：① 能写成脚本、CI 或 Hook 守卫的教训优先转自动化门禁，门禁上线后移入「已毕业」；② 无法机检的规则跨复盘批次命中 `seen >= 3` 后压成 1 到 2 句晋升 `AGENTS.md` Fork 段或 `.agents/rules/development-workflow.md`；③ 连续 30 天未再命中的 `seen 1` 条目归档清理。

## 活跃规则

### 契约与公开仓边界

- **跨仓或批量收敛模型规格前必须基于最新 `origin/main` 与当前真实源码核对字段，禁止用旧快照整文件覆盖已合入规格**（`seen 1` | 最近 `2026-12-01`）
  - 为什么：基于陈旧分支快照批量回写会静默回退刚合入的 `reasoning_efforts`、`checked_at` 与中性文案，同时把已清理的内部字段重新带回公开目录。
  - 反例：PR #174 覆盖回退了 PR #173 对 `docs/model-governance/specs/deepseek-flash.json` 的思考档位与来源引用，后续需在 PR #178 单独修复并重新收紧 `BASELINE_CEILINGS`。
  - 正例：PR #178 仅基于最新 `origin/main` 保留已移除 `billing.model_ratio` 的协议，同时恢复官方原文出处并下调 `routingBlocks=6`、`privateTermsSpecs=58` 棘轮上限。

- **跨平台（macOS Bash 3.2 与 Linux CI）脚本和门禁测试不得依赖本机 `.git/info/exclude` 或 Bash 4+ 特性**（`seen 1` | 最近 `2026-12-01`）
  - 为什么：开发者本机 `.git/info/exclude` 会忽略临时扩展目录（例如 `.agents/skills/`），若守卫测试直接把探测路径写进该目录，会在本机 `git check-ignore` 命中后意外放行而在干净 CI 失败；Bash 4 的 `mapfile`/`declare -A` 也会在 macOS 默认 `/bin/bash` 3.2 直接报错。
  - 反例：`scripts/ops/guard-worktree.test.mjs` 原先用 `.agents/skills/probe` 测受保护目录拦截，在本机因 `.git/info/exclude` 忽略 `.agents/skills/` 导致 `ln` 守卫测试误放行失败。
  - 正例：探测路径改用稳定受版本控制约束且不被本地 exclude 放行的目录（如 `.agents/rules/probe`），脚本坚持 POSIX/Bash 3.2 语法并在临时隔离仓库验证。

- **只读报价投影遇到单插件或多插件覆盖分歧必须回落 `dynamic`，任务插件多路由兼容字段须经共享解析函数覆盖全部同级构造器**（`seen 1` | 最近 `2026-12-06`）
  - 为什么：只对 `len(variants) > 1` 检查冲突会漏掉单插件 `plugin_billing_expr` 覆盖顶层表达式的场景，导致目录静默报出被覆盖的旧单价；在多路由任务插件里只改其中一个请求构造器，会让未改到的同级直连路由继续直接透传或未按预期校验与转换兼容字段。
  - 反例：PR #190 首轮实现中 `hasConflictingPluginVariants` 跳过单变体分支，且 `plugins/tasks/sora/plugin.js` 仅在 `buildSeedanceFlashCABody` 支持 `req.image` 首帧别名而遗漏同级直连路由构造器 `buildSeedanceFixedResBody`，被独立评审阻断。
  - 正例：任意插件变体表达式与顶层表达式冲突时统一回落 `dynamic`；将首帧兼容解析抽成共享 `resolveSeedanceFirstFrame` 供全部同级构造器复用并补齐表驱动回归测试。

- **修改模型治理规格时须保证 `specs/*.json` 限制值与 `modelcontracts/contracts.json` 产物 `required` 语义一致，且同步清理相互矛盾的 `sources[].quote` 条目（不得篡改已有引文原文）**（`seen 1` | 最近 `2026-12-06`）
  - 为什么：`docs/model-governance/specs/*.json` 声明 `min` 等数值限制，而 `modelcontracts/operations.go` 为可选引用槽位固定生成 `contracts.json` 的 `inputs[].required: false`；若 spec 中 `min >= 1` 与之冲突会让生成产物前后矛盾；更新 spec 数值时若保留与其矛盾的旧 `sources[].quote` 条目，会破坏可溯源审计，且历史引文只应核实后删改冗余条目而非改写原文。
  - 反例：PR #190 前的 `docs/model-governance/specs/seedance-2-5.json` 将可选 `reference_images.min` 设为 `1`，导致 `modelcontracts/contracts.json` 中 `video_multi_ref.inputs[reference_images]` 同时出现 `required: false` 与 `min: 1`；首轮提交 `4e50b23fe` 修正为 `min: 0` 后仍遗留内容为 `1-30 张` 的冗余旧 `sources[]` 条目。
  - 正例：在次轮提交 `8044e8bd2` 删除与主权威来源 `0-30 张` 矛盾的旧 `sources[]` 条目（保持其余 `sources[].quote` 原文不变），维持 `reference_images.min: 0` 与产物 `required: false` 一致，并重跑 `go run ./modelcontracts/gen` 与 `make model-contract-check`。

- **重生成 `modelcontracts/contracts.json` 后必须逐行核对参数投影差异并同步刷新 `router/testdata/issue-74/seedance-openai-catalog.json` 根版本号**（`seen 3` | 最近 `2026-12-08`）
  - 为什么：根 `version` 哈希变更会使 `./router` 的 `TestSeedance25AndFlashMultiGroupCapabilities` 失败；此外在带自声明 `parameters[]` 的生图规格上新增 `basis: "line_restricted"` 会关闭 `modelcontracts/operations.go` 的 `imagePlatformParameters()` 兜底注入（移除未审 `seed`/`n`/`quality` 平台兜底注入；透明背景 `background` 现已改为仅按模型规格显式声明，不再由平台兜底注入），仅跑 `go test ./modelcontracts` 不会暴露 `./router` 漂移或参数集收窄的下游影响。
  - 反例：PR #198、#199、#200 均在首次运行 `./router` 时因金标准第 1152 行根契约 `version` 失配失败；PR #200 为 `seedream-5-5`/`nano-banana-2-1` 增加 `basis: "line_restricted"` 时同步触发了模板默认参数退场。
  - 正例：每次 `go run ./modelcontracts/gen` 后核对 `git diff modelcontracts/contracts.json` 确认参数集与运行时一致，用 `OMNIMUX_UPDATE_GROUPED_VIDEO_FIXTURES=1 GOWORK=off go test ./router -run '^(TestRegisteredVideoProtocolCatalogAndRoutes|TestSeedance25AndFlashMultiGroupCapabilities)$' -count=1` 刷新样例并确认仅 `version` 行变更，随后实跑 `./router` 与 `contract-render-parity.test.ts`。

- **调整能力投影、参考槽下限或家族默认操作时，必须端到端核对跨槽约束（`inputGroups`）、非默认操作与必填数值轴**（`seen 2` | 最近 `2026-12-08`）
  - 为什么：把多模态参考槽单槽下限从 `min: 1` 改为 `min: 0` 而缺少跨槽 `inputGroups` 约束，会让客户端放行空素材提交并在网关运行时报错；对 `family: "llm"` 一刀切投影 `chat` 或留空 `context_window_tokens`/`max_output_tokens`，会让下游客户端把在售模型标为不可选或操作失真。
  - 反例：PR #196 收口 `seedance-2-5` `*-plus` 多模态槽位时一度遗漏跨槽至少 1 项约束（后在 PR #197 补齐 `inputGroups`）；PR #198 前 `jev*` 被无条件投影为 `chat` 且 `gemini-4-argon` 缺失上下文与输出上限。
  - 正例：调整 `modelcontracts/operations.go` 或规格操作/槽位后，对照已生成的 `operations[]`、`inputs[]`、`inputGroups`、家族数值轴与客户端消费规则补齐表驱动回归测试。

### 中继、重试与测试隔离

- **传输错误分类必须在 `ErrOptionWithHideErrMsg` 覆盖 `e.Err` 之前完成，且策略作用域须严格隔离并附反向回归测试**（`seen 1` | 最近 `2026-12-09`）
  - 为什么：`relaykit/types/error.go` 的 `ErrOptionWithHideErrMsg` 会用脱敏占位文本替换 `NewAPIError.Err`，导致下游（如 `RelayTaskSubmit`）直接用 `errors.Is(err, context.DeadlineExceeded)` 或 `net.Error.Timeout()` 判断永远失效；同时 `DoTaskApiRequest` 与非任务入口 `DoFormRequest` 同处 `relay/channel/api_request.go`，误将任务专属 504 策略套用到 `DoFormRequest` 会让音频转写与表单修图超时命中 `system_retry_exclusion` 而停止重试。
  - 反例：PR #204 初版在 `relay/relay_task.go` 直接解包超时仍返回 500；改为新增 `preserveTaskRequestTimeouts` 后又因未限定上下文意外替换了 `DoFormRequest` 的 `doRequest` 调用，被首轮独立评审阻断。
  - 正例：在 `doRequestWithErrorPolicy` 覆盖 `e.Err` 前按任务专用策略检测超时并附带 HTTP 504 状态码，仅由 `DoTaskApiRequest` 启用，并在 `relay/channel/api_request_getbody_test.go` 补充 `DoFormRequest` 保持 500 与 `DoTaskApiRequest` 映射 504 的双向回归测试。

- **任务与中继重试循环禁止在 `getChannel` 返回后以 `retryParam.GetRetry() > 0` 判断是否为重试或跨渠道切换，须显式追踪前次失败状态**（`seen 1` | 最近 `2026-12-09`）
  - 为什么：`service/channel_select.go` 的 `CacheGetRandomSatisfiedChannel` 在 `TokenGroup == "auto"` 且开启 `crossGroupRetry` 时，会在当前分组耗尽重试额度（含 `RetryTimes == 1`）返回渠道前或跨组推进时原地执行 `param.SetRetry(0)` 与 `param.ResetRetryNextTry()`；若外层循环用 `retryParam.GetRetry() > 0` 保护退避与计数清零分支，会漏掉同渠道最后一次退避并把前组退避计数带入下一分组。
  - 反例：PR #204 初版在 `controller/relay.go` 使用 `if retryParam.GetRetry() > 0 && lastFailedChannelID != 0`，在 `auto` 跨分组重试下漏退避且泄漏 `sameChannelRetries`，被首轮独立评审阻断。
  - 正例：改用 `lastFailedChannelID != 0` 识别失败后的后续尝试，同渠道继续重试递增退避、跨渠道或跨组切换立即清零计数，并在 `controller/relay_task_plugin_test.go` 补齐 `auto` + `crossGroupRetry` 回归用例。

- **非 `model` 包数据库单测必须自包含初始化方言列名（`model.InitLogDB()`）与 `i18n.Init()`，并以单用例 `-run '^TestName$' -count=1` 独立验收**（`seen 1` | 最近 `2026-12-09`）
  - 为什么：`model` 包保留字列名（如 `commonGroupCol`）在 `initCol()` 执行前为空字符串，`i18n.T` 在未调用 `i18n.Init()` 时会空指针 panic；整包或 `make test` 执行可能依赖前置测试残留的全局状态假性通过，独立运行单测即触发 SQL 语法错误与 panic。
  - 反例：PR #204 新增 `cross-channel failover skips backoff` 在全量 `make test` 中通过，但单独运行 `go test ./controller -run TestExecuteTaskSubmissionSameChannelBackoffAndTimeoutHandling -count=1` 时因 `commonGroupCol == ""` 拼出 `WHERE  = "default"` 并在 `i18n.T` 触发 panic。
  - 正例：凡在 `controller/` 等包内查询 `abilities`/`channels`/`users` 或调用 `getChannel` 的测试，均在各自夹具内显式设置 `common.SetDatabaseTypes`、`LOG_SQL_DSN=""`、`common.IsMasterNode=false` + `model.InitLogDB()` 及 `i18n.Init()`，并执行单用例 `-count=1` 复核。

- **新增用户或嵌入式接口必须同步登记 `accessTokenRouteRules` 与 `desktopEmbedAllowedRoutes`**（`seen 1` | 最近 `2026-12-28`）
  - 为什么：仅注册 Gin 路由而漏配 `middleware/access_token_routes.go`（PAT/App/CLI 会返回 403）或 `middleware/auth.go` 的 `desktopEmbedAllowedRoutes`（桌面嵌入式端会被拒绝），在仅测 Cookie 会话的单测下不会暴露。
  - 反例：PR #452 首版新增 `GET /api/influencer/styling/quick-picks` 时漏配上述两处登记，后续通过 `3f5c710c8` 补齐。
  - 正例：新增用户侧接口时同时检查 `accessTokenRouteRules`、`desktopEmbedAllowedRoutes` 并补齐携带 access token 与桌面嵌入头的单测（管理端作用域设计可参考 PR #382/#422 在同次提交中同步更新 `accessTokenRouteRules` 的写法）。

- **MySQL 跨用户事务必须按用户 ID 升序加行锁后再锁关联记录，并在入账前先认领唯一关系**（`seen 1` | 最近 `2026-12-28`）
  - 为什么：SQLite 序列化写入会掩盖并发死锁与竞态；MySQL 下若先读取互邀关系或未按固定顺序锁定多用户行，并发互邀会触发死锁或重复发放额度。
  - 反例：PR #461 互邀返利首版在加账前未先完成唯一认领，且互邀校验查询早于升序用户锁（后由 `2c181f88a`、`3cfae6057` 连续修复）。
  - 正例：跨用户写事务先按用户 ID 升序调用 `lockForUpdate(tx)`，再锁定并检查关联互邀记录，最后先写唯一认领记录再执行钱包入账，并注明 MySQL/PostgreSQL 是否已实测。

- **任务插件前置连接失败须映射可重试 503，固定分辨率故障切换 SKU 须在插件与 Go 适配器双处登记并保留分辨率用量字段**（`seen 1` | 最近 `2026-12-28`）
  - 为什么：直连 DNS/建连失败若未返回规范 503 错误包，重试层不会触发换线；仅改 JS 插件或仅改 Go 适配器会让固定分辨率备线 SKU 丢失校验或映射，而 `extractUsage` 若漏回传 `resolution` 会导致分档计费错档。
  - 反例：PR #442 修复了前置 DNS 503 换线与 `extractUsage` 中 `resolution` 用量回传（PR #444/#453 为同 PR 双端登记固定分辨率备线 SKU 的常规接入，且 #444 扩展了前置 503 匹配文本）。
  - 正例：新增固定分辨率备线 SKU 时同步更新 `plugins/tasks/sora/plugin.js` 与 `relay/channel/task/jsplugin/adaptor.go`，在 `extractUsage` 保留 `{ seconds, resolution }` 或 `{ units: 1, resolution }`，并对照 `relay/relay_task.go` 的 `isDeterministicUpstreamPreDispatchRejection` 补齐前置 503 换线回归测试。

### 审查、入队与收尾

- **分支启用 Merge Queue 后禁止本地直合并或无头 SHA 绑定的自动合并；入队与清理必须严格绑定最终 `head SHA` 与远端 `MERGED` 回执**（`seen 1` | 最近 `2026-12-01`）
  - 为什么：旧版 `worktree.sh ship` 在本地合并并试图直推 `main`，与远端 Merge Queue 规则冲突；同时对已过 `BEHIND` 状态的 PR 盲目重落基会洗掉已通过的 CI 与独立评审记录。
  - 反例：早先仅凭自称通过或旧 SHA 的记录推分支后直接请求合入，一旦中间补提交便失去审查绑定。
  - 正例：用 `review-packet.mjs` 生成绑定单一清洁提交的评审包，经独立子代理给出绑定 40 位 `head SHA` 的 `APPROVE`/`PASS` 后，由 `pr-enqueue.mjs` 校验 `merge-tree` 与全量必需检查再调用 `enqueuePullRequest(expectedHeadOid)` 入队，合入后由 `worktree.sh ship <task> --pr <num>` 核对远端状态并收尾。

## 已毕业（已转规则或门禁）

| 主题 | 落地位置 |
|---|---|
| PR 正文结构、占位符与公开仓边界预检（PR #176） | `scripts/ops/check-pr-body.mjs` 与 `scripts/ops/check-pr-body.test.mjs` |
| 模型规格公开卫生与可溯源棘轮门禁（PR #176 / #178） | `scripts/ops/check-spec-hygiene.mjs` 与 `scripts/ops/check-spec-traceability.mjs` |
| 必需检查跨分页、App 来源与 Head SHA 绑定校验 | `scripts/ops/required-pr-checks.mjs` 与 `scripts/ops/pr-wait.mjs` |
| 多模态参考跨槽最小总数约束与有效分组报价裁剪（PR #197） | `modelcontracts/operations.go`（`deriveOperationInputGroups`）与 `model/pricing_quote.go` |
| MVP / 分期裁剪披露与自引纯文生图拦截及运行时一致校验（PR #200） | `scripts/ops/check-spec-hygiene.mjs`（`undisclosed_mvp_restriction`）与 `relay/channel/task/sora/grok_imagine_image_test.go` |
| App 收费接口统一计费登记、防绕过静态扫描与行为契约回归门禁 | `router/app_billing_gate_test.go` 与 `controller/influencer_app_billing_test.go` |
