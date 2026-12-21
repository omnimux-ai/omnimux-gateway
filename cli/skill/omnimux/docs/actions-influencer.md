# 角色与参考视频创作

这些命令连接同一账号下的网页角色与作品，不要求选择模型或供应商。能发现命令不代表当前服务已开放生成；先读取可用选项。

## 公共素材与变体

先用 `omnimux schema assets.list` 确认 CLI 支持，再用 `omnimux assets catalog` 确认目标服务返回目录版本和筛选项。仅搜索或预览时到此类只读命令为止。

```bash
omnimux assets list --usage costume --media-type image --facet.gender=female
omnimux assets list --usage costume --media-type image --facet.gender=female --page 2 --catalog-version "$VERSION"
omnimux assets get "$ASSET_ID" --catalog-version "$VERSION"
omnimux assets resolve "$ASSET_ID" --revision "$REVISION" --variant "$VARIANT" --usage costume
```

`VERSION` 来自第一页的 `data.version`。

按语言分组查询时，先从目录 `markets` 核对支持范围，再用 `--market cn` 或 `--market non-cn`。MCP 列表传同名参数 `market`。遇到 `api/catalog_version_changed` 时丢弃旧页，按 `recovery` 从第一页重新查询。MCP 的 `omnimux_assets_list` 接收 `catalog_version` 和对象形式的 `facets`，例如 `{"gender":"female"}`。

`ASSET_ID` 和 `REVISION` 取自选中条目的 `id` 和 `revision`，`VARIANT` 取用户所选视图的 `key`。按 `asset_id`、`revision`、`variant`、`usage` 保存引用。使用前按用途解析，相对媒体路径以当前 Gateway 为基准。若已撤销或用途不符，请重新选择。旧版模板查询仍可用于兼容工作流。

## 公开目录查询（免登录）

无需配置访问令牌即可直接读取 `/influencer` 工作台全部公开目录数据：

```bash
omnimux influencer taxonomy --kind all --tier normal
omnimux influencer presets list --source all --tier normal
omnimux influencer presets get popino-jean-phil
omnimux influencer explore list --surface web --shelf presets --limit 10
omnimux influencer explore get <explore_id> --surface web
omnimux influencer templates list --slot costume --facet gender=female --page-size 12
omnimux influencer templates get costume-smart-trench
omnimux influencer styles list --kind all
omnimux influencer styles get motion-cel-animation
```

- `explore list` 返回的 `video_url` 可直接作为 `video create --video <url>` 的参考视频输入。
- `templates list|get` 返回的 `template_ref`（`/api/reference-templates/<id>/asset/<variant>`）可直接用于 `styling create --ref`，或直接使用 `--template <slot>=<id>[:<variant>]`；模板不可作为 `styling create --subject`。
- `styles list --kind motion` 返回的 `preview_video_url` 仅供预览展示，不可作参考视频输入（`use_prompt_only: true`），只取其中的 `prompt` 传入 `video create --prompt`。

## 发现与授权

- `omnimux influencer options`：读取人物三档、拟人猫狗、外观选项、当前规格和创建开关。
- `omnimux schema influencer.video.create`：读取一个动作的参数和风险。
- 沿用一次账号登录。旧凭据需重新登录并明确授权创作读取、生成以及消耗账号积分或订阅额度。
- 创建动作（`character.create`、`character.multiview`、`styling.create`、`upscale.create`、`video.create`）会消耗额度，只有已有明确用户授权覆盖相应创作时才使用 `--yes`。实际支付、充值或购买仍由人完成。

## 创建角色

```bash
omnimux influencer character create --type normal --brief '穿蓝色外套的成年人物' --request-id character-001 --dry-run
omnimux influencer character create --type normal --brief '穿蓝色外套的成年人物' --request-id character-001 --yes
omnimux influencer character create --model gpt-image-2.6 --view-mode portrait --aspect-ratio 3:4 --framing half_body --ref front=face.png --identity-lock --request-id char-design-001 --yes
omnimux influencer character list --page 1 --page-size 20
omnimux influencer character get <task_id>
omnimux influencer character multiview <task_id> --request-id multiview-001 --yes
```

`--type`：`normal`（默认）、`freak`、`total`、`cats`、`dogs`。`--selection` 是分类到选项编号数组的对象，例如 `'{"gender":["female"]}'`；实际选项从 `options` 或 `taxonomy` 读取。可选 `--reference-image` 接受本地图片或 HTTPS 地址，本地图片上限 5 MiB；设计流模式支持 `--model`、`--model-version`、`--view-mode`、`--aspect-ratio`、`--framing`、`--resolution`、最多 4 个 `--ref [slot=]<file-or-https>`（槽位 `front|half|full|side_full`）以及 `--identity-lock` / `--no-identity-lock`。

角色引用就是成功原始主图的 `task_id`。列表只列可复用的成功主图，失败与排队任务从任务历史查看。多角度图保留来源关系，不能继续作为多角度生成的父作品。

## 换装造型（Styling）与超分（Upscale）

```bash
omnimux influencer styling create --subject portrait.png --template costume=costume-smart-trench:default --framing half_body --aspect-ratio 3:4 --request-id style-001 --dry-run
omnimux influencer styling create --subject portrait.png --template costume=costume-smart-trench:default --request-id style-001 --yes
omnimux influencer upscale create --media-type image --source-task <task_id> --resolution 4K --request-id upscale-001 --yes
omnimux influencer upscale create --media-type video --video clip.mp4 --model volc-video-upscale-standard --scene ugc --enhance-style hd --request-id upscale-002 --yes
```

- `styling create` 需 1–10 张 `--subject` 主体照（禁止使用模板），搭配 `--template <slot>=<id>[:<variant>]`、`--ref <slot>=<file-or-url>`（槽位 `costume|pose|scene|style|accessory|furniture|animal|hair`）、`--selection` 或 `--prompt`（≤2000 字符）。
- `upscale create` 支持图片（`nano-banana-3`、`volc-image-upscale`）与视频（`volc-video-upscale-gen|standard|fast`），通过 `--source-task`、`--image` 或 `--video` 指定输入。

## 创建视频

```bash
omnimux influencer video inspect --video reference.mp4 --mode motion
omnimux influencer video create --character <task_id> --video reference.mp4 --request-id video-001 --dry-run
omnimux influencer video create --character <task_id> --video reference.mp4 --request-id video-001 --yes
```

- 用 `--character` 复用主图，也可重复使用 `--image` 提供有序图片；没有角色编号时第一张图片是主要角色。角色主图计入总共 1–30 张图片。
- `--video` 为本地参考视频或 HTTPS 地址；也可用互斥的 `--video-task` 引用本人成功视频。本地视频上限 100 MiB，真实时长由后台核验（`motion` 需 4–30 秒，按 5 秒保底出片计费；`replace` 需 5–30 秒），不填写时长参数。
- 默认 `--mode motion --resolution 720p`，可选 `--resolution 480p|720p|1080p`。运动交换采用明确指定的画幅，否则由后台按参考视频决定；`--mode replace` 保持来源比例，冲突会拒绝。
- `--aspect-ratio` 有效组合：`480p`/`720p`/`1080p` 均支持 `16:9`、`9:16`、`1:1`、`4:3`、`3:4`、`21:9`。原声、图片顺序和角色种类会保留。
- `--prompt` 可补充创作要求，不新增配音、发布或批量生成。
- `--input file.json` 可提供相应 HTTP 产品字段，不能与重叠的显式创作字段混用。禁止模型、分组、报价字段；`motion`/`replace` 模式下禁止手填视频时长字段。

## 爆款拆解复刻（Recreate）

`recreate` 先异步拆解参考视频（仅用于提取叙事结构，不把原视频传给生成模型），拿到编译后的提示词与时长后，再按两步法提交生成：

```bash
omnimux influencer recreate analyze --video reference.mp4 --image product.jpg --image-tag hero --prompt '迁移为我的商品' --dry-run
omnimux influencer recreate analyze --video reference.mp4 --image product.jpg --image-tag hero --prompt '迁移为我的商品'
omnimux influencer recreate wait <analysis_task_id> --timeout 600
omnimux influencer video create --mode recreate --image product.jpg --duration-sec <meta.duration_sec> --prompt '<compiled_prompt>' --request-id recreate-001 --yes
```

- `recreate analyze` 上传参考视频（本地上限 64 MiB、5–30 秒）和 1–30 张有序图片（可选重复 `--image-tag`，每项 ≤20 字符；可选分析意图 `--prompt` ≤1200 字符；可选 `--resolution 480p|720p|1080p`，默认 `720p`），返回 `task_id`；`recreate get` / `recreate wait` 取回拆解结果与编译提示词。
- `video create --mode recreate` 固定 `9:16` 画幅，支持 `480p`/`720p`/`1080p`（默认 `720p`），必须提供编译后的 `--prompt` 与来自分析结果的 `--duration-sec`（5–30 整数秒），**不可再传 `--video` 或 `--video-task`**。

## 等待、恢复与下载

```bash
omnimux influencer task list --kind video --status running
omnimux influencer task get <task_id>
omnimux influencer request get video-001
omnimux influencer task wait <task_id> --timeout 600
omnimux influencer task download <task_id> --output ./result.mp4
```

创建命令成功只表示已受理。`task get` 成功可以携带失败任务；`task wait` 只有任务成功且有可用成品时才成功。等待默认十分钟，可中断；超时返回 `api/wait_timeout`，云端任务继续，不重新生成、不取消。

上传前会在私密配置目录保存按账号和服务区分的恢复记录。保留 `request_id`，不要因为网络中断而换新编号：重新执行相同创建时先查回原请求，仅后台明确未受理时才以同号、原始内容重试；不会重新上传。相同编号换要求或更换本地文件内容会报冲突。未知结果先用 `influencer request get`，不要盲目重新收费生成。

下载必须明确 `--output`，已有文件默认拒绝覆盖；确需替换时加 `--overwrite`。下载到临时文件并验证长度、类型和文件头后才完成；失败只重取原任务成品。签名成品地址不会写入本地恢复记录或下载输出，账户凭据不会发给储存地址或随跳转转发。

`--dry-run` 完全离线：只核对本地能判断的内容，不读取账号凭据、不上传、不保存恢复记录、不自动升级。后台素材检查仍为待核验，不代表生成一定可受理或一定成功。

普通创建回执、任务查询、等待和历史列表只返回成品类型等安全信息，包含嵌套作品时也不显示临时访问凭证。公开选项图片仍可查看。取回原始成品请使用 `task download`；签名地址仅在下载内部使用。下载会拒绝分段响应，不能把视频片段当作完整成片。
