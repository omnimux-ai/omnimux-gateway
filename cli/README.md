# omnimux CLI

User-level command-line interface for **OmniMux**, a unified AI gateway built on the open-source [new-api](https://github.com/QuantumNous/new-api) project by [QuantumNous](https://github.com/QuantumNous).

OmniMux ("Your Content Commerce Team") is an AI content-commerce system for reference-video breakdown, product and character creation, and viral video recreation. This CLI is an advanced gateway access tool; its command inventory does not promise a complete social-publishing service or require website users to choose model IDs or routing groups. Current product scope: [brand authority](../docs/brand/README.md).

Query models, pricing, groups, and balance, and manage your own API tokens — with an **Agent RPC** JSON envelope (`contract_version: 1` since **0.3.0**) and a hard guarantee that `sk-` keys never touch stdout/stderr.

Breaking wire notes: [CHANGELOG.md](./CHANGELOG.md), [docs/ERROR_CONTRACT.md](./docs/ERROR_CONTRACT.md).

> **Package name:** published as `@omnimux/cli` on npm.  
> **Binary releases:** https://github.com/omnimux-ai/omnimux-gateway/releases (tags `cli-v*`)  
> **Source of truth:** this directory in the OmniMux gateway repository (`cli/`). Release binaries are attached to this repository's `cli-v*` GitHub Releases.

## Install

### One-liner (macOS / Linux)

```bash
curl -fsSL https://omnimux.ai/install.sh | bash
omnimux help
```

The installer downloads a prebuilt binary from [omnimux-ai/omnimux-gateway](https://github.com/omnimux-ai/omnimux-gateway/releases) into `/usr/local/bin` or `~/.local/bin`.

> **Agent skills are not bundled with this standalone binary.** To use the optional
> Agent skill packs, install the npm package instead (see below), then run
> `omnimux skill install --user` (or `--project` inside a repository). A source
> checkout can also be used with `OMNIMUX_SKILL_SOURCE=/path/to/cli/skill`.

Version pin:

```bash
curl -fsSL https://omnimux.ai/install.sh | bash -s -- --version 0.9.3
```

### npm / pnpm / bun (Node >= 18 or Bun — recommended for AI Agents & Skills)

```bash
npm install -g @omnimux/cli    # or: pnpm add -g @omnimux/cli  /  bun add -g @omnimux/cli
omnimux skill install --user --target auto   # installs Core skills (9) to ~/.agents + detected hosts
omnimux login                                # browser device-code sign-in
omnimux doctor                               # verify CLI, auth, skills, and gateway health
```

### Hackable (inspect published package source)

```bash
npm pack @omnimux/cli
tar -xzf omnimux-cli-*.tgz && cd package
npm link
omnimux help
```

### Windows

```powershell
powershell -c "irm https://omnimux.ai/install.ps1 | iex"
omnimux help
```

Or npm: `npm install -g @omnimux/cli` (needed for the optional Agent skills; the standalone `.exe` does not include them). Or download `omnimux-windows-x64.exe` from GitHub Releases.

## Default instance

The CLI connects to the official instance **`https://omnimux.ai`** out of the box — no configuration needed for public commands like `omnimux pricing`. Self-hosted users (or anyone targeting another instance) override it with `--base-url`, the `OMNIMUX_BASE_URL` env var, or `omnimux config set base_url <url>`.

## Quick start

```bash
# 1. (Optional) Point the CLI at your own instance — it defaults to the
#    official instance https://omnimux.ai
omnimux config set base_url https://your-instance.example.com

# 2. Sign in via browser (device code). Stores system access token + user_id
#    securely (0600 secrets file). Replaces any existing system PAT.
omnimux login

# Manual alternative (if you already have a PAT from the web console):
#   omnimux config set access_token <your-access-token>
#   omnimux config set user_id <your-user-id>

# 3. First commands
omnimux pricing --pretty      # public, no token needed
omnimux models --pretty
omnimux balance --pretty

# 4. (Optional) Agent skills — npm install only
omnimux skill install --user  # ~/.agents/skills/<id>; or --project inside a repo
```

Everything is also overridable per-invocation: `omnimux --base-url https://... models`, or via env vars `OMNIMUX_BASE_URL` / `OMNIMUX_ACCESS_TOKEN` / `OMNIMUX_USER_ID`. Priority: **flag > env > config file > built-in default (`https://omnimux.ai`)**.

## Social Ops (official TikTok direct)

Social commands target the official TikTok direct integration (`--provider tiktok_direct`). The legacy `zernio` proxy has been retired — passing `--provider zernio` fails locally with a migration notice before any HTTP request is sent.

`social accounts`, `connect`, `disconnect`, `post`, and `post-status` require `--provider tiktok_direct`; `social creator-info <accountId>` defaults to `tiktok_direct` (and also accepts `--provider tiktok_direct`). Examples:

```bash
omnimux social accounts --provider tiktok_direct
omnimux social creator-info <account-id> --provider tiktok_direct
omnimux social post --provider tiktok_direct --accounts <account-id> \
  --media https://cdn.example.com/slide1.jpg,https://cdn.example.com/slide2.webp \
  --title "Spring Lookbook" --description "Shop the drop" \
  --photo-cover-index 0 --is-aigc=false
omnimux social post-status <post-id> --provider tiktok_direct --no-refresh
```

For `social post`, TikTok compliance and photo-draft options can be passed via flags (`--title`, `--description`, `--photo-cover-index`, `--is-aigc` / `--no-is-aigc`, `--privacy-level`, `--allow-comment` / `--no-allow-comment`, `--allow-duet` / `--no-allow-duet`, `--allow-stitch` / `--no-allow-stitch`, `--commercial-content`, `--your-brand`, `--branded-content`, `--music-usage-confirmed`) or structured `--tiktok-options '<json>'`. Missing or unknown CLI providers fail before HTTP; the gateway rejects invalid providers with 400 and cross-source resources with 409. The Agent RPC envelope remains version 1. See [CHANGELOG.md](./CHANGELOG.md) for historical release notes, including 0.4.0 credential storage and hosted commands.

## Commands

| Command | Description |
|---------|-------------|
| `omnimux models` | Models available to you |
| `omnimux pricing` | Public model price list (no token needed) |
| `omnimux assets catalog\|list\|get\|collections\|resolve` | Search public assets and resolve a saved revision and variant |
| `omnimux groups` | Your groups and ratios |
| `omnimux balance` | Balance and usage (adds `derived.*_usd` fields) |
| `omnimux tokens` | List API tokens (keys always masked) |
| `omnimux tokens create <name> [--group=g] [--quota=usd]` | Create a token; the key is never displayed. Output includes `token_id` — from the server response when available, otherwise resolved via a follow-up masked list call |
| `omnimux tokens switch-group <id> <group>` | Move a token to another group |
| `omnimux tokens copy <id>` | Copy the real key straight to the clipboard |
| `omnimux tokens apply <id> <file>` | Replace `__OMNIMUX_TOKEN_<id>__` in a file with the real key, atomically |
| `omnimux tokens exec <id> [--timeout=sec] -- <cmd...>` | Run a command with `__OMNIMUX_TOKEN_<id>__` substituted per `argv` element in-memory (no shell joining); child stdout/stderr sanitized. Child timeout: 300s default, override with `--timeout=<sec>` |
| `omnimux login [--no-open \| --no-wait \| --resume <id>]` | Browser device-code login (interactive or Agent split-flow); stores account PAT |
| `omnimux logout` | Clear stored access token and user_id |
| `omnimux doctor [--offline]` | Check CLI install channel, config, auth status, skill sync, and gateway connectivity |
| `omnimux scan-config <file>` | Show a config file with secrets redacted (best-effort) |
| `omnimux config [status\|get\|set\|unset]` | View/set `base_url`, `user_id`, `access_token`, `default_token_id`, `auto_update` |
| `omnimux discover [-q <kw>]` | Search built-in CLI commands and live gateway models with measured health and pricing (`-u` shows outage models) |
| `omnimux inspect <model>` | Inspect model capability contract, pricing, and measured health |
| `omnimux read <url>` | Convert any public webpage URL into Markdown or JSON via `/v1/reader` (`--dry-run`, `-o`) |
| `omnimux run <model> ...` | Invoke any `/v1/*` or `/suno/*` model endpoint with in-memory `sk-` key resolution and optional `--wait` / `-o` |
| `omnimux files quota\|upload\|upload-url` | Inspect file quota or upload local files / remote URLs to gateway file storage |
| `omnimux runs list\|get\|artifacts\|usage` | Track async tasks, download task artifacts, and summarize personal usage logs |
| `omnimux voices [--query=q] [--scene=s]` | Search 68 Doubao TTS 3.0 voices (no auth needed) |
| `omnimux whoami` | Display signed-in user profile, groups, USD quota, and `default_token_id` |
| `omnimux wallet info\|history\|subscriptions\|plans\|redeem\|topup` | Inspect payment methods, order history, plans/subscriptions, redeem vouchers, or create hosted browser checkout links |
| `omnimux research transcript\|search\|channel\|comments\|video` | Extract TikTok/YouTube hooks, query normalized creator metrics across `yt`, `tt`, `rd`, `x`, `xhs`, `dy`, `ig`, and extract MP4 videos across WeChat Channels, TikTok, Douyin, Xiaohongshu, Kuaishou, Instagram, X, and Bilibili |
| `omnimux social status\|seats\|accounts\|connect\|disconnect\|creator-info\|media\|post\|post-status` | Official TikTok direct (`--provider tiktok_direct`) seat quota, account connection, creator-info check, and video / photo-carousel inbox drafts |
| `omnimux inspiration status\|categories\|public\|get\|list\|item\|tags\|publish\|share` | Public & cloud inspiration catalog discovery, category filtering, and share-link publishing |
| `omnimux mcp serve\|tools [--surface curated\|full] [--toolsets <csv>] [--read-only]` | Zero-dependency Stdio MCP server exposing 18 curated domain tools by default (or full CLI leaves with `--surface full`) and `omnimux://skills/*` resources |
| `omnimux setup [check\|--host <name>]` | Inspect host integrations and install/preview MCP & skill configs |
| `omnimux skill status\|list\|read\|install\|update\|uninstall` | Manage flat Agent skills (`--user`, `--project`, `--dir`, `--target`, `--profile core\|all`) |
| `omnimux update [--check] [--force]` | Self-update (npm global or release binary). Also migrates legacy `geminix.cc` `base_url` → official default |
| `omnimux upgrade` | Alias for `update` |
| `omnimux schema [leaf]` | Machine-readable command catalog (`contract_version: 1`) |
| `omnimux help` | Usage overview |

Global flags: `--base-url <url>`, `--pretty`, `--version`, `--check` / `--force` (for `update`), `--no-auto-update`.

### Public assets

The assets commands read the public catalog on the configured Gateway. Run `omnimux schema assets.list` for the available filters.

Use `omnimux assets list --market cn` or `--market non-cn` to select a language group. Check `markets` in the catalog first. The CLI has its own visibility rules, so a matching group does not guarantee mobile availability.

```bash
omnimux assets catalog
omnimux assets list --usage costume --media-type image --facet.gender=female
omnimux assets get costume-new-chinese
omnimux assets collections
omnimux assets resolve costume-new-chinese --revision <revision> --variant back --usage costume
```

Use `--facet.gender=female` or pass several attributes as a JSON object with `--facets '{"gender":"female","category":"modern"}'`. For MCP, call `omnimux_assets_list` with `{"usage":"costume","facets":{"gender":"female","category":"modern"}}`. Read the supported attribute names and values from `assets catalog`.

When requesting the next page, reuse the filters and pass the first page's `data.version` as `--catalog-version`. If the catalog changes mid-query, discard the accumulated pages and start the search again. Persist the asset ID, its `revision`, and the variant key. Resolve the reference for its intended usage before passing it to a creation tool. Resolve any relative media path against the configured Gateway origin.

For `omnimux influencer styling create --input styling.json`, a saved entry in `references` can omit the URL. For example, use `{"slot":"costume","template_id":"costume-new-chinese","revision":"<revision>","variant":"back"}` with the revision from `assets get`. The Gateway resolves the selected image when it accepts the request. Omitting `variant` selects that revision's default.

### Auto-update (default on)

On normal command runs, the CLI checks and runs self-update before executing the command (at most once per 24h, 5s fetch timeout):

- **Default:** enabled
- **Disable permanently:** `omnimux config set auto_update false`
- **Disable via env:** `export OMNIMUX_AUTO_UPDATE=0`
- **Disable once:** `omnimux --no-auto-update <command>`
- **Re-enable:** `omnimux config set auto_update true` or `omnimux config unset auto_update`
- Update notices are attached to `meta.notices.update` inside the `stdout` JSON envelope (suppressible via `OMNIMUX_NO_UPDATE_NOTIFIER=1`). The current process finishes on the old version; the next run uses the new one.
- Skipped for `--dry-run`, `--version`, `update`/`upgrade`, `source`/`unknown` install channels, and when offline, throttled, or disabled.

## Security

- **Keys never print.** Token list/show responses mask `key` fields; the real key flows only from the API into the clipboard (child-process pipe), a placeholder in your config file (atomic write), or a child command (output re-sanitized). No command can be made to echo a full `sk-` key.
- **Secrets are stored properly.** `access_token` goes to `~/.config/omnimux/secrets.json` (mode `0600`) on every platform; never to `config.json`.
- **Output contract (Agent RPC).** Success: stdout `{ ok, data, meta }`; errors: stderr `{ ok:false, error, meta }` (typed `type`/`subtype`/`recovery`). Exit: `0` ok, `1` api, `2` config/auth, `3` usage, `4` network, `5` internal, `10` confirmation. See `docs/ERROR_CONTRACT.md`. Discover commands with `omnimux schema`.
- **User-level only.** The CLI ships no admin endpoints; `test/no-admin.test.js` scans the source and fails the build if any admin route prefix appears. For instance operations/administration, use the separate `newapi` agent skill.

## AI editor skill

Package ships a **flat** skill tree under `skill/` (21 skills total: 9 **Core** + 12 **Library**). The tree ships in the npm package and source checkout; the standalone installer binary does not embed it. Install:

```bash
omnimux skill install --user                        # ~/.agents/skills/<id> (Core 9 skills)
omnimux skill install --user --target auto          # ~/.agents/skills + detected ~/.claude, ~/.codex, ~/.workbuddy-ai
omnimux skill install --user --target claude        # ~/.claude/skills/<id>
omnimux skill install --dir /custom/skills          # explicit custom skills directory
omnimux skill install --user --profile all          # install all 21 skills (Core + Library)
omnimux skill install --project                     # <repo>/.agents/skills/<id>
omnimux skill status
omnimux skill update                                # sync all registered scopes/directories
```

| Mode | Behavior |
| --- | --- |
| **link** (default) | Each `<root>/<id>` → package `skill/<id>` |
| **copy** | Snapshot + `.omnimux-skill-meta.json`; run `skill update` after CLI upgrades |

| Profile | Role | Skill IDs |
| --- | --- | --- |
| `core` (default) | Shared CLI hub | `omnimux` |
| `core` (default) | CLI domain workflows | `omnimux-research`, `omnimux-influencer`, `omnimux-social` |
| `core` (default) | Flagship creative methodology | `recreate-viral-video`, `video-analysis`, `video-creation`, `image-creation`, `slideshow-creation` |
| `library` (`--profile all` or `--only`) | Specialized video & storyboard library | `video-script-creation`, `video-prompt-generation`, `ugc-commerce-video-skill`, `video-storyboard`, `video-storyboard-planning`, `app-social-video` |
| `library` (`--profile all` or `--only`) | Specialized e-commerce image & visual library | `image-recreation`, `social-card`, `product-image-set`, `multi-angle-product-image`, `a-plus-content`, `infographic` |

There is **no** nested `packs/` layer — Agents discover skills as siblings.

If you installed the standalone binary, switch to the npm package (or set `OMNIMUX_SKILL_SOURCE` to a source checkout's `cli/skill`) before running `skill install`. Restart your AI agent afterwards so it rescans skills.

## Development

```bash
cd cli
bun test                    # unit + guard tests (contract tests skip without a live instance)
bun src/bin.js help         # run from source
bun run build:binaries      # dist/ single-file binaries for 4 platforms (requires bun)
```

### Releasing (maintainers / Agents)

See `cli/AGENTS.md`.

- Bump `package.json` version → tag **`cli-vX.Y.Z`** on monorepo → CI builds binaries, publishes them to this repository's `cli-v*` GitHub Releases, and publishes `@omnimux/cli` to npm via Trusted Publishing (OIDC).
- Do not tag CLI releases as bare `vX.Y.Z` (gateway workflows).

Live-instance contract tests:

```bash
OMNIMUX_TEST_BASE_URL=http://localhost:7001 \
OMNIMUX_ACCESS_TOKEN=... OMNIMUX_USER_ID=... \
bun test test/contract.test.js
```

## License & attribution

This project is a fork of [new-api](https://github.com/QuantumNous/new-api), Copyright © QuantumNous and contributors, licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)**. See `LICENSE` and `NOTICE` at the repository root. All upstream attribution is preserved as required.

## Character and reference-video creation

Public `/influencer` catalog datasets are readable without signing in (`taxonomy`, `presets`, `explore`, `templates`, `styles`). Account-level creation commands share characters and generation history with the web workbench. Read `omnimux influencer options` first: the configured service must support and enable creation. Old credentials must explicitly authorize the new creation permissions through login.

```bash
# Public catalog queries (no access token needed)
omnimux influencer taxonomy --kind character --tier normal
omnimux influencer presets list --source all --tier normal
omnimux influencer explore list --surface web --shelf presets --limit 10
omnimux influencer templates list --slot costume --facet gender=female --page-size 12
omnimux influencer styles list --kind motion

# Owner-scoped creation and task recovery (requires login)
omnimux influencer character create --brief 'adult character in a blue coat' --request-id character-001 --dry-run
omnimux influencer character create --brief 'adult character in a blue coat' --request-id character-001 --yes
omnimux influencer character list
omnimux influencer character multiview <character_task_id> --request-id views-001 --yes
omnimux influencer styling create --subject portrait.png --template costume=costume-smart-trench:default --request-id style-001 --yes
omnimux influencer upscale create --media-type image --source-task <character_task_id> --resolution 4K --request-id upscale-001 --yes
omnimux influencer video create --character <character_task_id> --video reference.mp4 --request-id video-001 --yes
omnimux influencer video inspect --video reference.mp4 --mode motion
omnimux influencer recreate analyze --video reference.mp4 --image product.jpg --image-tag hero
omnimux influencer recreate wait <analysis_task_id> --timeout 600
omnimux influencer video create --mode recreate --image product.jpg --duration-sec 8 --prompt "<compiled_prompt>" --request-id recreate-001 --yes
omnimux influencer task wait <task_id> --timeout 600
omnimux influencer task download <task_id> --output ./result.mp4
omnimux influencer request get video-001
```

Creation consumes account credits/subscription quota; use `--yes` only with matching authorization. It returns acceptance immediately, not completed media. `task get` reads any owned status; `task wait` succeeds only for generation success with an artifact. Timeout/interruption leaves the cloud task running.

Types: `normal` (default), `freak`, `total`, `cats`, `dogs`. `--selection` is a JSON category-to-option-ID-array object obtained from options or `influencer taxonomy`, and `--reference-image` (or repeatable `--ref [slot=]<file-or-https>` with `--model`/`--view-mode`) attaches style/identity references. `styling create` pairs 1–10 `--subject` images with `--template <slot>=<id>[:<variant>]` or `--ref <slot>=<file-or-url>` and styling options. `upscale create` enhances images (`nano-banana-3`, `volc-image-upscale`) or videos (`volc-video-upscale-gen|standard|fast`) from `--source-task` or local/remote media. Video uses `--character` and/or ordered repeated `--image` references (1–30 total), with `--video` or `--video-task` for `motion`/`replace`. Defaults are `motion` and `720p`; all three tiers (`480p`, `720p`, `1080p`) support `16:9`, `9:16`, `1:1`, `4:3`, `3:4`, and `21:9`. Replace mode preserves the reference aspect. For viral recreation (`--mode recreate`), run `influencer recreate analyze` + `recreate wait` first, then pass the returned `prompt` and `meta.duration_sec` via `--duration-sec` (5–30 seconds, fixed `9:16`, supports `480p`/`720p`/`1080p` defaulting to `720p`) without `--video` or `--video-task`. Local images are capped at 5 MiB each (10 MiB for `nano-banana-3` upscale); reference video at 100 MiB for `video create` (`motion`/`replace`), 64 MiB for `recreate analyze`, and 200 MiB for `upscale create`. The server inspects real duration (`4–30s` for `motion`, `5–30s` for `replace`/`recreate`), without a client media-tool dependency. `--input` accepts product JSON fields without overlapping explicit inputs. No consumer group selection is supported.

A private 0600 recovery record is atomically stored under the configuration directory, partitioned by server/account, before uploads. Retain the client `request_id`; after uncertain submission, lookup precedes any retry, and a confirmed missing request can only reuse the exact persisted body. Changed intent/files with the same ID fail. Never switch to a new request ID to recover an unknown outcome. `--dry-run` stays offline and performs only local validation, with server media inspection marked pending.

Downloads require `--output`, refuse overwrite unless `--overwrite` is explicit, stream through a temporary sibling, and verify media/length before completion. Signed media URLs are not printed or journaled and account credentials are not sent to storage or forwarded through redirects. See `omnimux schema`, the [creation guide](skill/omnimux/docs/actions-influencer.md), and the [error contract](docs/ERROR_CONTRACT.md).
