---
name: datafinder-analytics
description: >-
  Read-only Volcengine DataFinder (国内版增长分析) analytics through cmd/datafinder-cli. Use when a
  task needs DataFinder event metadata, dashboards, saved reports, or event/funnel/retention
  analysis, or asks to inspect 国内版 DataFinder 行为数据、看板、报表、漏斗或留存. Always query metadata
  first, then dashboards/reports or analysis, and keep every request inside the configured
  project_id/app_id scope.
---

# DataFinder Analytics（只读）

通过仓库内 Go CLI `cmd/datafinder-cli` 查询火山引擎 DataFinder。CLI 输出紧凑 JSON（stdout），错误 JSON 写到 stderr 并以非零退出码结束。

## 只读边界（硬约束）

- 只允许以下只读子命令：`meta`、`dashboards`、`report`、`event`、`funnel`、`retention`。不要试图调用创建/修改/删除类 OpenAPI（虚拟事件、分群、看板等），CLI 也没有这类命令。
- 不要用 `curl` 或自写脚本绕过 CLI 直连 OpenAPI；CLI 内置 `ak-v1` 签名与 Scope 校验。
- 所有请求锁定环境变量 `DATAFINDER_PROJECT_ID` / `DATAFINDER_APP_ID`。不要传其他 `--app-id` / `--project-id`，否则本地返回 `OUT_OF_SCOPE`。
- 不要在命令、日志或回复中打印 `DATAFINDER_AK`、`DATAFINDER_SK` 或 `Authorization` 头。

## 环境变量前提

| 变量 | 说明 |
| --- | --- |
| `DATAFINDER_AK` / `DATAFINDER_SK` | 实时查询凭据；仅本地环境变量读取，`--dry-run` 不需要 |
| `DATAFINDER_PROJECT_ID` | 项目 ID（数字字符串），Scope 锁定值 |
| `DATAFINDER_APP_ID` | 应用 ID（数字字符串），Scope 锁定值 |
| `DATAFINDER_API_HOST` | 可选，默认 `https://analytics.volcengineapi.com` |

缺少/为空时：`AK/SK` 返回 `MISSING_CREDENTIALS`，`PROJECT_ID/APP_ID` 返回 `OUT_OF_SCOPE`。

## 执行顺序：先元数据 → 再看板/报表或分析

1. **确认事件名与属性名**（不要凭空猜事件名）：
   ```bash
   go run ./cmd/datafinder-cli meta --kind events --limit 100
   go run ./cmd/datafinder-cli meta --kind params --limit 100
   go run ./cmd/datafinder-cli meta --kind user_profiles --limit 100
   ```
   `--limit` 在本地截断返回列表，同时给出 `total` 与 `returned`。
2. **需要已保存的看板/报表时**：
   ```bash
   go run ./cmd/datafinder-cli dashboards
   go run ./cmd/datafinder-cli report --id <report_id> [--count 30]
   ```
   看板输出为 `{"dashboards":[{"id":"<字符串ID>","name":"..."}]}`；用返回的字符串 `id` 继续查报表。看板/报表 ID 是 16–20 位大整数，始终按完整数字字符串传递，不要转成浮点数。
3. **需要临时分析时**（`event` / `funnel` / `retention` 都调用只读 `POST /datafinder/openapi/v1/analysis`，`/datafinder` 为官方 context-path）：
   ```bash
   go run ./cmd/datafinder-cli event --name <event_name> --indicator pv \
     --start 2026-01-01 --end 2026-01-07 [--granularity day|hour] [--group <prop>] [--group-type event_param|common_param|profile]
   go run ./cmd/datafinder-cli funnel --steps <e1>,<e2>,... \
     --start 2026-01-01 --end 2026-01-07 [--window-days 1] [--group <prop>]
   go run ./cmd/datafinder-cli retention --first <event1> --return <event2> \
     --start 2026-01-01 --end 2026-01-07 [--days 7]
   ```
   - `--indicator pv` 对应事件总次数（`events`），`uv` 对应总人数（`event_users`）。
   - `--group-type` 默认 `event_param`；公共属性（如 `os_name`、`app_version`）用 `common_param`；用户属性用 `profile`。
   - 漏斗 `--steps` 需要 2..10 个事件；`funnel` 的 `--group <prop>` 写入 `profile_groups_v2` 且 `property_type` 固定为 `profile`；`retention` 没有 `--group` 参数。

## 先预检再发真实请求

任意子命令都可加 `--dry-run`：只输出脱敏后的方法、路径、查询串和 JSON 请求体，不发网络请求、无需 AK/SK（仍需 `PROJECT_ID` / `APP_ID`）。改完参数先 `--dry-run` 核对事件名、日期范围、分组和 DSL 结构，再执行真实查询。

```bash
go run ./cmd/datafinder-cli event --name <event_name> --start 2026-01-01 --end 2026-01-07 --dry-run
```

## 日期与口径

- `--start` / `--end` 必须是 `YYYY-MM-DD`，按 `Asia/Shanghai` 自然日解释，闭区间。
- 查询窗口限定 1..31 个自然日，超限或格式错误、`end < start` 均在本地返回 `INVALID_DATE`。
- DSL 的 `periods[].range` 为 `[start 00:00:00, end 23:59:59]` 的 Unix 秒（UTC+8），`timezone` 固定 `Asia/Shanghai`。
- 输出中的 `total` 是 API 返回条数，`returned` 是本地截断后的条数；做结论前先看这两个字段，避免把截断结果当全量。

## 错误码速查

| 错误码 | 含义 |
| --- | --- |
| `OUT_OF_SCOPE` | 缺少/非法/跨出配置的 `project_id` 或 `app_id`，请求在本地被拦截 |
| `INVALID_DATE` | 日期格式错误、`end < start` 或跨度不在 1..31 天 |
| `INVALID_ARGUMENT` | 参数非法（kind、indicator、granularity、steps、report id 等） |
| `MISSING_CREDENTIALS` | 实时请求缺少 `DATAFINDER_AK` / `DATAFINDER_SK` |
| `INVALID_CONFIG` | `DATAFINDER_API_HOST` 不是合法 http(s) origin |
| `API_ERROR` | 上游 HTTP 非 2xx 或响应 `code != 200` |
| `NETWORK_ERROR` | 请求构造/发送/读取失败 |
| `INVALID_RESPONSE` | 响应不是预期 JSON 结构或看板/报表 ID 非法 |

## 节省 Token 的用法

- 直接用 CLI 输出的紧凑 JSON，不要重复转格式或拉取整份元数据；用 `--limit`、`--count` 控制返回量。
- 先查 `meta --kind events` 确认事件名，再查分析，减少无效查询。
- 需要多次调用时先 `go build -trimpath -o /tmp/datafinder-cli ./cmd/datafinder-cli`，用编译产物替代反复 `go run`。
- 汇报时只摘取与问题相关的数字与 `result_status`，不要粘贴整个响应体。
