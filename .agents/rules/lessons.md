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
