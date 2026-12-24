# Changelog — `@omnimux/cli`

## 0.9.3

### Added

- Added the `app-social-video` CLI skill thin shell and cross-repo skill kernel checksum verification script (`cli/scripts/verify-skill-kernel-sync.mjs`, `cli/skill/kernel-checksums.json`) (`#400`, `51cc72bfb`).

### Changed

- Raised the `omnimux influencer styling create` `max_subject_images` limit from `3` to `10` across CLI input validation, `omnimux schema`, and `omnimux` skill docs (`#378`, `12407b9c9`).
- Aligned shared G2-G9 and visual skill kernels, research references, and sync hardening across CLI skill packs (`#403`, `a74d41f32`; `#404`, `08d1c1fa5`).
- Removed middle-dot separators from `social-card` HTML templates/validator, neutralized host hints in `social-card/references/platform-specs.md` (`#404`, `9933ea91c`), and rebuilt `cli/src/data/embedded-core-skills.js` for `0.9.3`.

## 0.9.2

### Added

- Enabled the `hair` reference slot (8 styling reference slots total) in `omnimux influencer styling create` (`--ref hair=...`, `--template hair=...`, and `--input` JSON `references`) and `omnimux schema` (`#328`, `983ebb06c`).

### Changed

- Updated `omnimux-influencer` (`SKILL.md`), `omnimux` (`docs/actions-influencer.md`), and `image-creation` (`OMNIMUX.md`) skill guides for the `hair` slot within the 8-reference styling cap (`#328`, `983ebb06c`, `ecededf05`), and rebuilt `cli/src/data/embedded-core-skills.js`.

## 0.9.1

### Changed

- Default local Stdio MCP (`omnimux mcp serve` and `omnimux mcp tools`) now converges from 97 CLI leaf tools to 18 curated domain tools across 8 default toolsets (`account`, `media`, `assets`, `influencer`, `inspiration`, `social`, `research`, `relay`; 12 read-only tools under `--read-only`), while preserving `omnimux_assets_catalog`, `omnimux_assets_list`, and `omnimux_assets_resolve` as standalone tools.
- Added `--surface curated|full` (restoring all 97 CLI leaves when requested) and Stdio `--toolsets <csv>` (including opt-in `hosted` 2 tools) across `omnimux mcp` and `omnimux setup`, and refreshed `omnimux help`, `cli/README.md`, and `omnimux` skill documentation.

### Security

- Hardened MCP CLI argv serialization (`buildLeafArgv` now emits `--<flag>=<value>` for all value-bearing flags and rejects `"-"`-prefixed positional values) and `omnimux hosted` flag parsing (`takeFlagValue` missing-value guards and full `=` value preservation) to prevent flag injection (`--yes`, `--dry-run`, `--base-url`) from bypassing risk gates.

## 0.9.0

### Added

- Public asset catalog command domain `omnimux assets` (`catalog`, `list`, `get`, `collections`, `resolve`) with versioned pagination (`--catalog-version`), language group filtering (`--market cn|non-cn`), and structured attribute facet filters (`--facet.<key>=<value>`, `--facets '{...}'`), plus matching read-only Stdio MCP tools (`omnimux_assets_catalog`, `omnimux_assets_list`, `omnimux_assets_get`, `omnimux_assets_collections`, `omnimux_assets_resolve`).
- Revision-pinned saved asset references in `omnimux influencer styling create --input` (`template_id`, `revision`, and optional `variant` without requiring raw media URLs; resolved server-side by the gateway).

### Changed

- Documented `api/catalog_version_changed` mid-pagination recovery in `cli/docs/ERROR_CONTRACT.md`, refreshed `omnimux` and `omnimux-influencer` skills plus `cli/README.md`, and rejected missing filter values before issuing unfiltered asset requests.

### Availability

- Public asset catalog commands require a gateway exposing `/api/assets/v1` (live on `omnimux.ai`).

## 0.8.0

### Added

- `omnimux doctor [--offline]` diagnostics checking install channel, non-secret config, PAT/`sk-` hygiene, `default_token_id`, multi-host skill sync drift (`dangling_link`), gateway `/api/status` + `/api/user/self`, and remote `/api/mcp` discovery readiness.
- Multi-host tiered `omnimux skill` sync (`9` Core default via `--profile core` + `11` Library via `--profile all` or `--only <ids>`), `--target agents|claude|codex|workbuddy|auto|all`, `--dir <path>`, dangling-symlink resilience, and `src/data/embedded-core-skills.js` (`cli/scripts/build-embedded-skills.mjs`) fallback for standalone binaries.
- Three Core business skills (`omnimux-research`, `omnimux-influencer`, `omnimux-social`), updated `OMNIMUX.md` runtime bindings across all 16 existing skills, and expanded `cli/skill/omnimux/docs/{setup,actions-research,actions-run,actions-social}.md`.
- `omnimux mcp` (`serve`, `tools [--read-only]`, `remote [--check] [--toolsets]`), `omnimux setup` (`check`, `--host`, `--transport stdio|http`, `--toolsets`, `--print-config`, `--dry-run`, `--yes`), and portable `.plugin` bundle packaging (`cli/scripts/build-plugins.mjs`, `cli/plugin/omnimux-mcp/` with Python helper scripts).
- `omnimux inspiration` (`status`, `categories`, `public`, `get`, `list`, `item`, `tags`, `publish`, `share`) and `omnimux social seats`.
- `omnimux influencer` expansions: `video inspect`, `recreate analyze`/`wait` + `--mode recreate` (64 MiB validation), `styling create`, `upscale create` (4K image and video), unauthenticated public catalog commands (`taxonomy`, `presets`, `explore`, `templates`, `styles`), and `seedance-2-5` dynamic generation tiers.
- Unified 8-platform `omnimux research video` MP4 extraction including WeChat Channels (`wx`) streaming decryption proxy.

### Changed

- Aligned `video inspect` duration bounds and typed HTTP error subtypes (`ERROR_CONTRACT.md`).
- Hardened `setup check` secret guards, `mcp` excluded read-only leaves (`doctor`, `skill.*`, umbrella `inspiration`), and Python plugin helper alignment with gateway presign/task schemas.

### Availability

- Streamable HTTP remote MCP (`omnimux mcp remote`, `omnimux setup --transport http`) requires a gateway instance with `/api/mcp` and OAuth metadata routes enabled; `stdio` (`omnimux mcp serve`) remains the default transport, and `omnimux doctor` marks absent remote MCP discovery as `warn` without failing overall health.

## 0.7.0

### Added

- `omnimux discover` and `omnimux inspect` to search built-in CLI capabilities and live gateway models alongside measured health metrics, pricing, and model contracts.
- `omnimux read <url>` wrapper for `/v1/reader` (`jina-reader-v1`) supporting Markdown/JSON extraction, selectors, `--no-cache`, `-o`, and offline `--dry-run`.
- `omnimux run <model>` generic gateway executor for `/v1/*` and `/suno/*` endpoints (`/v1/chat/completions`, `/v1/video/generations`, `/v1/videos`, `/v1/images/generations`, `/v1/audio/speech`, `/v1/responses`) with in-memory `sk-` key resolution, automatic `data`-family chat payload shaping, optional `--wait` async polling, binary `-o` file writes, and offline `--dry-run`.
- `omnimux files` (`quota`, `upload`, `upload-url`), `omnimux runs` (`list`, `get`, `artifacts`, `usage`), `omnimux whoami`, `omnimux wallet` (`info`, `history`, `subscriptions`, `plans`, `redeem`, `topup`), and non-secret `default_token_id` configuration support (`OMNIMUX_DEFAULT_TOKEN_ID` / `config set default_token_id`), registering 18 new leaves in `omnimux schema`.
- Instagram (`ig`) search and creator channel support in `omnimux research search` and `omnimux research channel`.

### Security

- In-memory API key lookup (`src/lib/relay.js`) never persists `sk-` keys or exposes credentials in stdout, stderr, or saved files (using `sanitizeDeep` on parsed JSON payloads and `sanitize` on text outputs).
- `wallet topup` creates hosted checkout URLs only via `openUrl` without auto-completing payment in terminal, propagates gateway `paymentError` rejections, and surfaces least-privilege `wallet:write` guidance when using default browser device-login tokens (`wallet:read` + `usage:read`).

## 0.6.0

### Added

- `omnimux research` read-only command domain (`transcript`, `search`, `channel`, `comments`) registered in `omnimux schema` (`auth: "full"`, `risk: "read"`, server-side `--dry-run`, `90s` non-retrying POST requests), standardized error subtypes (`unsupported_platform`, `rate_limited`, `upstream_blocked`, `upstream_unavailable`, `insufficient_balance`), and signed CDN media URL / secret redaction.

### Security

- Hardened browser URL opening (`src/lib/open-url.js`) and skill installation path/layout validation (`src/lib/skill.js`).

### Changed

- Configured `@omnimux/cli` package repository metadata for npm Trusted Publishing (OIDC) provenance.

## 0.5.3

### Fixed

- `putBinary`, `omnimux social post`, and `omnimux hosted` local file uploads now forward gateway-signed presigned PUT headers (including `If-None-Match`, stripping `Host` and retaining a `Content-Type` fallback) and optional `upload_method`.

### Changed

- `omnimux influencer video create` (input validation, `omnimux schema`, `cli/README.md`, and `cli/skill/omnimux/docs/actions-influencer.md`) now defaults to and requires `--resolution 1080p` (retiring `480p`/`720p`), accepts aspect ratios `16:9`, `9:16`, `1:1`, `4:3`, `3:4`, and `21:9`, and limits total character and reference images (`--character` + `--image`) to 1–10.

## 0.5.2

### Added

- `omnimux social creator-info <accountId> [--provider tiktok_direct]` to query live TikTok creator publishing settings and constraints.
- `omnimux social post` supports TikTok photo carousel drafts (`MEDIA_UPLOAD`) with `--title`, `--description`, `--photo-cover-index`, and `--is-aigc` (and matching keys in `--tiktok-options`), alongside single-video drafts and Direct Post compliance flags.
- `omnimux social post-status` passes through the gateway's non-terminal `sent_to_inbox` status returned for `SEND_TO_USER_INBOX` deliveries.

### Changed

- Social commands (`accounts`, `connect`, `disconnect`, `post`, `post-status`, `creator-info`) converge on the official `tiktok_direct` provider; passing a retired provider fails locally before any network request with migration guidance.
- Upgraded `omnimux voices` (embedded voice catalog, `--model` filter, `capabilities` output, and command schema/examples) to the 68 official Doubao TTS 3.0 (`seed-tts-3.0`) preset voices and retired legacy `seed-audio-1.0` voice entries.
- Updated `omnimux update`, `install.sh`, and `install.ps1` to resolve `cli-v*` binary releases from `omnimux-ai/omnimux-gateway`.

## 0.5.1

### Fixed

- Restored complete `SKILL.md` bodies for the `image-creation` and `social-card` skills. The 0.5.0 npm package shipped frontmatter-only files without a closing delimiter, so Agents could not load either skill.
- Rewrote the remaining host-tool references in those two packs (`render-html-to-png`, `workflow-slideshow-persist`, `generate-image`, …) as visible-capability contracts bound to `OMNIMUX.md`.
- Removed the vendored product-skill copies from the monorepo's `.agents/skills/`; `cli/skill/` is the single source again, which prevents the drift that made `.agents/skills/omnimux` lag behind the package.

## 0.5.0

### Added

- Character/video creation commands for querying product options, generating and reusing character sheets, optional multiview sheets, creating reference-driven videos, and reading account-owned task history and artifacts.
- Durable local request receipts, server-backed duplicate-submission protection, bounded resumable waits and verified file downloads without default overwriting.
- Explicit creator authorization through the existing device login. Existing credentials require a newly approved grant; upgrading alone does not add permission.
- Signed artifact addresses remain private, and downloads reject partial responses and incomplete files.
- Includes the inspiration sharing/category commands from the previously unpublished 0.4.1–0.4.4 source updates, plus voice discovery.

### Availability

- Requires a gateway exposing `/api/influencer/v1` and enabling new CLI creations. Read `influencer options` before creating; command availability does not prove that generation is currently enabled.
- Reference videos must be 4–30 seconds. Creation acceptance is not delivery; query or wait for the original task and download its completed artifact.

## 0.4.4

### Added

- `omnimux inspiration categories [--group <key>]` command to list curated inspiration community categories with explicit required and optional field metadata.
- Updated `omnimux inspiration publish` and `share` help text with explicit `(必填)` and `(可选)` indicators on every option.

## 0.4.3

### Added

- `omnimux inspiration publish` automatically uploads local files when `--media <path>` or `--cover <path>` points to a local file. Local media files are streamed directly to Cloudflare R2 (`omnimux-files`) via the gateway file service before publishing.
- Automatic media type detection from local file extensions (e.g. `.png`, `.jpg`, `.webp` default to `image`, else `video`).
- `uploadGatewayFile` helper in `src/lib/upload.js` for multipart streaming file uploads to the gateway.

## 0.4.2

### Added

- `omnimux inspiration share <inspiration_id>` — turn a row that already lives in the cloud inspiration library into a direct link. Cloud rows are permanent, so the link does not expire.
- `--expire 3days|forever` on `publish` and `share` to override the default window.
- `--id` / `--inspiration-id` accepted as the id spelling on `share`.

### Changed

- `publish` and `share` now call the single share entry (`POST /api/inspiration/v1/share`) with an explicit `source`; the previous `/publish` path remains available on the gateway as a compatibility alias.

## 0.4.1

### Added

- `omnimux inspiration publish` — publish inspiration assets with category validation and automatic storage tiering (`omnimux-files` for users with 72h expiry, `omnimux-inspiration` for admins with permanent access).
- `omnimux inspiration get <share_id>` — retrieve published inspiration details directly by share id.
- Supports reading prompt payloads directly from local text or JSON files via `--prompt <file_path>`.

## 0.4.0

### Breaking changes

- Social accounts, connect, disconnect, post and post-status commands require `--provider zernio|tiktok_direct`. Missing or unknown providers fail locally with usage exit code 3 before any request. There is no default provider.
- GET/DELETE requests carry `provider` in the query; POST requests carry it in the JSON body. Cross-source account/post requests are rejected by the gateway with HTTP 409.
- Credentials now use `~/.config/omnimux/secrets.json` (mode `0600`) on every platform, with shared credential-slot support. Existing CLI-managed file credentials are preserved. Keychain-only users must sign in again or securely configure a credential; updating the CLI does not rotate a PAT.

### Included since 0.3.0

- User-level hosted channel, order and task commands with typed validation and expanded tests.
- Social seat summaries and official TikTok connect platform validation.
- Hosted-operation guidance and UGC/video skills with talking-head pacing and identity guidance.
- The Agent RPC envelope remains `contract_version: 1`.

### Upgrade and migration

```bash
omnimux update                         # binary installation
npm install -g @omnimux/cli@0.4.0      # npm installation
omnimux --version
omnimux social accounts --provider zernio
omnimux social accounts --provider tiktok_direct
omnimux social post-status <post-id> --provider zernio --no-refresh
```

Update saved scripts to pass the source explicitly for all five social operations. Upgrade alone cannot rewrite consumer scripts. Use `omnimux schema` for command contracts. The gateway began enforcing the provider requirement at **2026-09-07 07:25:20 UTC+8 (2026-09-06T23:25:20Z)**; this is separate from the CLI release date.

## 0.3.0

**Breaking: Agent RPC wire contract (`contract_version: 1`).**

### Breaking changes

- Success stdout is always `{ "ok": true, "data": ..., "meta": { "command", "cli_version", "contract_version" } }`. Former top-level fields live under **`data`**.
- Errors are JSON on **stderr** (`ok: false`, `error.type` / `subtype` / `recovery`), not plain text lines.
- Exit codes: `0` ok, `1` api, `2` config/auth, `3` usage, `4` network, `5` internal, `10` confirmation.
- Agents must branch on `ok` / `error.type` / exit code — never on free-text `message`.

### Added

- `omnimux schema [leaf]` — machine-readable command catalog
- Login split-flow: `login --no-wait`, `login --resume <flow_id>`, `login status [--verify]` (server `device_code` never printed)
- Risk gates: `--dry-run` (fail-closed when unsupported), `--yes` for high-risk writes (exit 10)
- `meta.notices` for update / skills drift (suppress with `OMNIMUX_NO_*_NOTIFIER`)
- `omnimux skill read <id>` — package `SKILL.md` (npm/source; binary without `skill/` → typed error)
- Normative docs: `docs/ERROR_CONTRACT.md`

### Migration

```bash
# Before 0.3.0
omnimux models | jq '.data'

# After 0.3.0
omnimux models | jq '.data'   # envelope; business payload under .data
# errors:
omnimux models 2>err.json; jq '.error.type' err.json
```

See `docs/ERROR_CONTRACT.md` and `skill/omnimux/SKILL.md`.

## 0.2.x

Prior user-level CLI releases (models, pricing, tokens, skills, social). See git tags `cli-v0.2.*`.
