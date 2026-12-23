---
name: omnimux
description: "User-level hub for OmniMux CLI: install/login/doctor, discover/inspect/run models, webpage reading, multi-platform research & video extraction, AI Influencer Studio (character/styling/upscale/recreate), official TikTok direct drafts, voices, wallet, and secret-safe token handling. Use for OmniMux account, CLI, and execution tasks. Not for instance admin (use newapi)."
---

# SKILL: omnimux

OmniMux ("Your Content Commerce Team") is built on the open-source [new-api](https://github.com/QuantumNous/new-api) project. This skill is the **shared** CLI hub for **`@omnimux/cli`** (`omnimux`): installation, browser device-code auth, diagnostics (`doctor`), model discovery and invocation (`discover`/`inspect`/`run`), multi-platform research (`research`), AI character/styling/upscale/recreate creation (`influencer`), official TikTok direct drafts (`social`), and secret-safe API token management.

**Product boundary:** This skill owns **account, diagnostics, secrets, and CLI execution** for end users on a configured instance. Creative methodologies and domain workflows live in **sibling peer skills** installed flat under each host's skills directory (default Core profile: 9 skills; full Library profile: 21 skills). Command availability does not guarantee every feature is enabled on a target server — verify with `omnimux doctor`, `omnimux discover`, `omnimux inspect`, or `omnimux influencer options`. For gateway administration (channels, inventory, health, smoke tests), use the separate `newapi` skill.

## Output contract (Agent RPC) — branch table

Every `omnimux` command (except `tokens exec` **after** the child spawns) outputs:

| Stream | Shape |
|--------|-------|
| Success stdout | `{ "ok": true, "data": ..., "meta": { "command", "cli_version", "contract_version" } }` |
| Error stderr | `{ "ok": false, "error": { "type", "subtype", "message", "hint?", "recovery?", "retryable" }, "meta": ... }` |

**Branch only on** `ok`, `error.type`, `error.subtype`, `error.retryable`, `error.recovery`, and exit code. **Never** branch on `message` prose.

| `error.type` | exit | Action |
|---|---|---|
| `usage` | 3 | Fix argv; inspect `omnimux schema <leaf>` |
| `config` / `auth` | 2 | Follow `error.recovery`, `omnimux doctor`, or `omnimux login --no-wait` |
| `api` | 1 | Branch on `subtype`; respect `retryable` and `retry_after_sec` |
| `network` | 4 | Retry with backoff; preserve request/idempotency keys |
| `internal` | 5 | Report bug; do not blind-retry |
| `confirmation` | 10 | Verify existing explicit user approval covers `error.action` + `error.risk`; use `--yes` only when covered |

Discoverability: `omnimux schema`, `omnimux schema <leaf>`, `omnimux skill read <id>`, package `docs/ERROR_CONTRACT.md`.

Optional success `meta.notices.update` / `meta.notices.skills` carry upgrade/drift hints — suppressible with `OMNIMUX_NO_UPDATE_NOTIFIER=1` / `OMNIMUX_NO_SKILLS_NOTIFIER=1`.

## Login split-flow (required for Agents)

Never poll synchronously in the same turn while waiting for browser approval:

```bash
# Turn 1 — start flow and end turn so the user can approve in browser
omnimux login --no-wait
# -> data.verification_url, data.user_code, data.flow_id  (never device_code)

# Turn 2 — after user confirms browser approval
omnimux login --resume <flow_id>

# Verify environment, auth, skills, and connectivity
omnimux doctor
```

## Safety & confirmation rules

1. **Discover before choosing models or parameters:** Run `omnimux discover -q <topic>` and `omnimux inspect <model>` (or `omnimux influencer options` / `omnimux influencer taxonomy`) rather than guessing model IDs or limits.
2. **Never expose `sk-` keys or account PATs:** Never print tokens, read `~/.config/omnimux/secrets.json`, read `.env` credentials, or read clipboard contents after `omnimux tokens copy`.
3. **Do NOT put an `sk-` key in `OMNIMUX_ACCESS_TOKEN`:** `OMNIMUX_ACCESS_TOKEN` is the account PAT used alongside `OMNIMUX_USER_ID` (managed by `omnimux login`). For `/v1/*` model calls, store a non-secret token ID via `omnimux config set default_token_id <id>` and let `omnimux run` / `omnimux read` resolve the `sk-` key strictly in memory (or use `tokens exec` with `__OMNIMUX_TOKEN_{id}__` for external tools).
4. **Preview first with `--dry-run`:** Always run `--dry-run` before paid or mutating operations when supported (`run`, `read`, `files upload`, `influencer *.create`, `influencer recreate analyze`, `tokens create/apply`, `wallet redeem/topup`).
5. **High-risk confirmation (exit 10) & payments:** When stderr returns `error.type == "confirmation"`, inspect `error.action` and `error.risk`. Pass `--yes` only if the user already approved that exact action/risk; otherwise ask first. `wallet topup` creates a hosted checkout URL only — humans complete real-money payments in the browser.
6. **Idempotent recovery on unknown outcomes:** Retain `--request-id` (for `influencer`) and `--idempotency-key` (for `social post`) across timeouts or uncertain results. Query `omnimux influencer request get <id>` or `omnimux runs get <task_id>` before ever retrying; never switch IDs to recover an unknown charge.
7. **External social writes (`social post`):** Run `omnimux social creator-info <account_id> --provider tiktok_direct` first, display the target account, draft/post options, and compliance flags (`--is-aigc`, `--privacy-level`, etc.), and get explicit approval before calling `social post`.

## How to execute

1. **First invocation:** Read `docs/setup.md` for installation (`npm install -g @omnimux/cli`), multi-host skill installation, authentication, and secret isolation.
2. **Pick the matching action doc** from the table below and read it before running complex workflows.
3. **Check live state:** Run `omnimux doctor` if configuration, skills, or login state is uncertain.

## Public reference assets

For public scenes, outfits, poses and other references, check `omnimux schema assets.list` and `omnimux assets catalog` before searching. No login or generation is needed. Use [the reference guide](docs/actions-influencer.md) for filters, pagination and resolution. Save `asset_id`, `revision`, `variant` and `usage`. Resolve again for that use before reuse. If resolution fails, stop using that reference.

## Actions & reference docs

| Domain / Action | Purpose | Details |
| --- | --- | --- |
| `doctor` | Check CLI channel, config, auth, skill sync, gateway health | `docs/setup.md` |
| `login` / `logout` / `config` / `update` / `skill` / `mcp` / `setup` | Auth, non-secret config, self-update, multi-host skill sync, stdio MCP server & host setup | `docs/setup.md` |
| `discover` / `inspect` / `read` / `run` / `files` / `runs` | Search models + health, inspect contracts, extract URLs, invoke `/v1/*` & `/suno/*`, upload media, track tasks | `docs/actions-run.md` |
| `voices` / `models` / `pricing` / `groups` / `balance` / `whoami` / `wallet` | Search 68 TTS 3.0 voices, inspect models/pricing/balance/profile/orders/topup | `docs/actions-query.md`, `docs/actions-run.md` |
| `tokens` (`create`, `switch-group`, `copy`, `apply`, `exec`, `scan-config`) | Manage tokens and inject/execute `sk-` keys safely | `docs/actions-token.md`, `docs/actions-config.md`, `docs/actions-exec.md` |
| `research` (`transcript`, `search`, `channel`, `comments`, `video`) | Extract opening hooks, search 7 platforms, inspect creator metrics & comments, download MP4 from 8 platforms | `docs/actions-research.md` |
| `influencer` (`taxonomy`, `presets`, `explore`, `templates`, `styles`, `options`, `character`, `styling`, `upscale`, `recreate`, `video`, `task`, `request`) | Unauthenticated catalog queries, character design (`gpt-image-2.6`), 8-slot styling, image/video upscale, viral recreate, motion/replace video | `docs/actions-influencer.md` |
| `social` & `inspiration` | Official `tiktok_direct` account connection, `creator-info`, single-video & photo-carousel (`MEDIA_UPLOAD`) inbox drafts, `inspiration` sharing | `docs/actions-social.md` |
| `hosted` | Legacy opt-in distribution channel commands (not part of standard consumer offering) | `docs/actions-hosted.md` |

## Command quick reference

| Command | Usage | Summary |
| --- | --- | --- |
| `doctor` | `omnimux doctor [--offline]` | Environment, auth, skill-sync, and gateway health check |
| `setup` | `omnimux setup check \| --host <name> [--transport stdio\|http] [--surface curated\|full] [--toolsets <csv>] [--print-config\|--dry-run\|--yes]` | Configure Claude, Codex, Cursor, WorkBuddy, Antigravity, or generic MCP host |
| `mcp` | `omnimux mcp serve\|tools [--surface curated\|full] [--toolsets <csv>] [--read-only]` | Expose 18 curated domain tools by default (or full CLI leaves via `--surface full`) & `omnimux://skills/*` resources over stdio MCP |
| `login` | `omnimux login [--no-wait \| --resume <id> \| status --verify]` | Device-code browser login |
| `config` | `omnimux config [status\|get\|set\|unset] ...` | `base_url`, `user_id`, `access_token`, `default_token_id`, `auto_update` |
| `skill` | `omnimux skill status\|list\|read\|install\|update\|uninstall ...` | Multi-host flat skill management (`--user`, `--project`, `--dir`, `--target`, `--profile`) |
| `update` | `omnimux update [--check] [--force]` | Self-update CLI and sync registered skills |
| `discover` | `omnimux discover [-q <kw>] [--family=...] [-u]` | Search CLI commands & live gateway models with health/pricing |
| `inspect` | `omnimux inspect <model>` | Show model contract, pricing, and measured health |
| `read` | `omnimux read <url> [--format=markdown\|json]` | Convert public webpage via `/v1/reader` |
| `run` | `omnimux run <model> [-i '<json>'] [--prompt '...'] [-w [sec]] [-o <file>]` | Invoke `/v1/*` or `/suno/*` with in-memory `sk-` lookup |
| `files` | `omnimux files quota\|upload\|upload-url` | Inspect quota or upload media assets |
| `runs` | `omnimux runs list\|get\|artifacts\|usage` | Track async tasks, download artifacts, inspect usage logs |
| `research` | `omnimux research transcript\|search\|channel\|comments\|video` | Multi-platform research & 8-platform MP4 extraction |
| `assets` | `omnimux assets catalog\|list\|get\|collections\|resolve` | Find public reference assets and resolve specific variants |
| `influencer` | `omnimux influencer <catalog\|character\|styling\|upscale\|recreate\|video\|task\|request>` | AI Influencer Studio workflows (`video inspect`, `recreate`, `styling`, `upscale`) |
| `social` | `omnimux social status\|seats\|accounts\|connect\|creator-info\|media\|post\|post-status --provider tiktok_direct` | Official TikTok direct drafts, seat balance & delivery status |
| `inspiration` | `omnimux inspiration status\|categories\|public\|get\|list\|item\|tags\|publish\|share` | Inspiration catalog browse, query, and share links |
| `voices` | `omnimux voices [--query=q] [--scene=s] [--language=l]` | Search 68 Doubao TTS 3.0 voices |
| `models` / `pricing` / `groups` / `balance` / `whoami` / `wallet` | `omnimux <cmd>` | Account, pricing, balance, subscriptions & topup URLs |
| `tokens` / `scan-config` | `omnimux tokens [create\|switch-group\|copy\|apply\|exec]` | Secret-safe token operations |

## Sibling peer skills (Core vs Library)

`omnimux skill install` installs flat sibling directories under each target skill root (`~/.agents/skills/<id>` by default, or `~/.claude/skills/<id>`, `~/.codex/skills/<id>` via `--target`, or `--dir <path>`). Default profile is **`core`** (9 skills) to keep agent context focused; install the full catalog with `--profile all` or add individual skills with `--only <id1,id2>`.

### Core profile (`--profile core`, default)

| Skill ID | Focus |
| --- | --- |
| `omnimux` | Shared CLI hub: auth, `doctor`, `discover`/`inspect`/`run`, tokens & secrets |
| `omnimux-research` | Viral search (7 platforms), hooks/comments, 8-platform MP4 extraction, webpage reader |
| `omnimux-influencer` | Unauthenticated catalogs, character design, 8-slot styling, 4K/video upscale, recreate & motion |
| `omnimux-social` | Official `tiktok_direct` creator-info, video & photo carousel (`MEDIA_UPLOAD`) drafts, `inspiration` |
| `recreate-viral-video` | Viral/reference video structure transfer & original recreation planning |
| `video-analysis` | Shot, hook, pacing, and conversion breakdown |
| `video-creation` | Talking-head & multi-take video production planning + generation handoff |
| `image-creation` | General image creative direction + generation/styling/upscale handoff |
| `slideshow-creation` | Multi-page social carousels (Xiaohongshu / Douyin / TikTok Photo) |

### Library profile (`--profile all` or `--only <id>`)

| Skill ID | Focus |
| --- | --- |
| `video-script-creation` | Short-video scripts, hooks, and voiceover copy |
| `video-prompt-generation` | Script/storyboard to model prompt packs |
| `ugc-commerce-video-skill` | UGC e-commerce short-video conversion scripts |
| `video-storyboard` | Lightweight shot list and lens table |
| `video-storyboard-planning` | Deep storyboard and scene planning |
| `image-recreation` | Reference-image safe adaptation |
| `social-card` | Social covers and card decks |
| `product-image-set` | E-commerce listing image sets |
| `multi-angle-product-image` | Same-SKU multi-angle consistency |
| `a-plus-content` | A+ and detail-page content modules |
| `infographic` | Structured knowledge visuals and infographics |
| `app-social-video` | Mobile App and SaaS short videos and launch carousels |

Install and maintain:

```bash
npm install -g @omnimux/cli
omnimux skill install --user --target auto          # installs Core (9 skills)
omnimux skill install --user --profile all          # installs all 21 skills
omnimux skill status
omnimux doctor
```
