---
name: omnimux-influencer
description: >-
  OmniMux AI 角色与视频创作工作台：免登录查询角色分类/预设/动作探索/8槽位参考模板/风格目录；创建与复用 AI 角色主图
  （gpt-image-2.6 多视角与身份锁定）、8 槽位换装造型（styling）、图片 4K 与视频 AI 超分（upscale）、
  参考视频拆解复刻（recreate analyze/wait -> video create --mode recreate）与动作迁移（seedance-2-5 480p/720p/1080p）。
  激活：查找公共素材或参考图、生成 AI 角色/模特、角色多视角、商品换装/换背景/加家具宠物、图片/视频高清超分、上传参考视频拆解复刻同款。
  不应激活：纯文案脚本（用 video-script-creation）、纯多平台社媒检索（用 omnimux-research）。
metadata:
  version: "1.0.0"
  author: omnimux
  publicationStatus: public
  codeExecutionCore: false
  category: influencer
  tags: [influencer, character, styling, upscale, video-recreate, seedance]
  compatibility: OmniMux CLI flat skill under cli/skill/omnimux-influencer/. Pair with sibling skill `omnimux`.
---

# OmniMux AI 角色、换装、超分与视频复刻（OmniMux Influencer）

直连 `/influencer` 账号工作台（与网页端共享角色库、模板与任务历史），无需自行选择路由分组。开始前阅读 sibling skill **`omnimux`**；完整参数与限制见 `omnimux` 的 `docs/actions-influencer.md` 与 [`OMNIMUX.md`](OMNIMUX.md)。

## 查找和复用公共参考图

仅查询素材时无需登录或生成。先用 `omnimux assets catalog` 查看当前目录的用途、分类与筛选项，再用 `omnimux assets list --usage scene --media-type image` 查询。通过 MCP 时使用 `omnimux_assets_catalog` 和 `omnimux_assets_list`。首屏返回的版本用于后续分页，遇到 `catalog_version_changed` 时从第一页重新查询。

按语言选品时先检查目录的 `markets`，再传 `--market cn` 或 `--market non-cn`。MCP 列表使用同名参数 `market`。App 只读获准在该端展示的中文组素材，不能从 CLI 结果推断 App 可见性。

保存选中素材的 `asset_id`、`revision`、`variant` 和 `usage`。复用时用 `omnimux_assets_resolve` 按原修订、选中的视图与实际用途解析。解析失败就停止使用该引用，不能改用缩略图、历史地址或其他视图。个人上传、商品和社区推荐沿用各自入口。

## 能力地图

| 阶段 | 命令 | 鉴权 / 费用 |
| --- | --- | --- |
| **公开目录浏览** | `influencer taxonomy` / `presets` / `explore` / `templates` / `styles` | 免登录、免费 |
| **读取当前开关与选项** | `omnimux influencer options` | 需登录、只读 |
| **AI 角色主图与多视角** | `influencer character create\|list\|get\|multiview` | 消耗积分，需 `--yes` |
| **8 槽位换装造型** | `influencer styling create`（`costume\|pose\|scene\|style\|accessory\|furniture\|animal\|hair`） | 消耗积分，需 `--yes` |
| **图片 / 视频 AI 超分** | `influencer upscale create`（`nano-banana-3` 2K/4K/8K、`volc-video-upscale-*`） | 消耗积分，需 `--yes` |
| **两步法爆款拆解复刻** | `influencer recreate analyze\|wait` -> `influencer video create --mode recreate` | 分析只写任务；出片消耗积分需 `--yes` |
| **动作迁移 / 人物替换** | `influencer video create --mode motion\|replace` | 消耗积分，需 `--yes` |
| **恢复与下载** | `influencer request get` / `task list\|get\|wait\|download` | 只读，需显式 `--output` |

## 关键护栏（必须遵守）

1. **先预览、再确认、最后 `--yes`**：所有带计费的 `*.create` 与 `character multiview` 命令先跑 `--dry-run`，向用户说明操作、分辨率和潜在积分消耗并获确认后再加 `--yes` 提交。
2. **保留 `request_id` 防止重复扣费**：每次创建传入唯一且持久的 `--request-id`。网络中断或超时先用 `omnimux influencer request get <id>` 查回原请求，确认未受理才用原编号原参数重试，严禁换新编号重发。
3. **核实模板与参考视频边界**：
   - `templates list|get` 返回的模板仅可作为 `styling create --template/--ref`，**严禁**作为 `--subject` 主体。
   - `styles list --kind motion` 的 `preview_video_url` 仅作预览展示（`use_prompt_only: true`），只取 `prompt` 传给 `video create --prompt`，不可直接当参考视频。
   - `recreate` 必须先 `recreate analyze` + `recreate wait`，再将编译后的 `--prompt` 与 `--duration-sec` 传给 `video create --mode recreate`（固定 `9:16`，不可传 `--video`/`--video-task`）。
4. **受理不等于成品交付**：`*.create` 返回成功仅代表任务已受理，必须跟进 `task wait <task_id>` 并使用 `task download <task_id> --output <file>` 核验落盘。
