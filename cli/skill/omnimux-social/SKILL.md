---
name: omnimux-social
description: >-
  TikTok 官方直连草稿发布与灵感分享：检查 TikTok 账号连接、查询创作者实时发布规则（creator-info）、
  上传视频或图文素材、发送单视频或图文轮播（MEDIA_UPLOAD）草稿至 TikTok 收件箱并追踪状态（sent_to_inbox），
  以及将作品与提示词发布/分享到灵感社区（inspiration）。
  激活：连接 TikTok 账号、查 TikTok 发布权限、上传视频/图文轮播草稿到 TikTok、分享灵感链接。
  不应激活：未授权平台发布（当前不支持抖音/小红书/B站/快手/视频号发布）、纯视频剪辑生成。
metadata:
  version: "1.0.0"
  author: omnimux
  publicationStatus: public
  codeExecutionCore: false
  category: social
  tags: [social, tiktok, draft-upload, media-upload, inspiration]
  compatibility: OmniMux CLI flat skill under cli/skill/omnimux-social/. Pair with sibling skill `omnimux`.
---

# TikTok 官方直连草稿与灵感分享（OmniMux Social）

通过官方直连渠道（`--provider tiktok_direct`）管理已绑定的 TikTok 账号并上传视频或图文轮播草稿，同时支持灵感社区链接分享。开始前阅读 sibling skill **`omnimux`**；详细命令见 `omnimux` 的 `docs/actions-social.md` 与 [`OMNIMUX.md`](OMNIMUX.md)。

## 真实能力边界（必须向用户如实说明）

1. **当前仅支持 `--provider tiktok_direct`**：历史 `zernio` 代理已退役；传 `--provider zernio` 会在本地直接报错。
2. **线上主线为「收件箱草稿上传」（`sent_to_inbox`）**：视频或图文轮播（`MEDIA_UPLOAD`）默认送达创作者 TikTok App 收件箱由用户最终确认发布；公开直发（`video.publish`）受平台审核约束默认关闭（开启时默认 `SELF_ONLY`），且不提供自动排程定时或大陆平台发布。
3. **严格人工确认与幂等护栏**：
   - 提交 `social post` 前**必须先跑 `omnimux social creator-info <account_id> --provider tiktok_direct`** 核对隐私级别与互动开关，向用户完整展示目标账号、标题、素材数量、隐私选项与 `--is-aigc` AI 内容声明后获得明确确认再发送。
   - 必须传稳定的 `--idempotency-key`；超时或结果未知时先查 `social post-status`，严禁换新键重投导致重复草稿。
4. **灵感分享权限**：`inspiration categories` 与 `inspiration get` 免登录可读；`inspiration publish`/`share` 需登录，普通用户上传本地素材默认 72 小时有效期（`--expire 3days|forever`）。
