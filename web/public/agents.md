# OmniMux MCP, CLI & Skills for AI Agents

Fetch the canonical guide at `https://omnimux.ai/agents.md` (`curl -fsSL https://omnimux.ai/agents.md`).

OmniMux ("AI Social Marketing Content Automation Platform") is a local-first AI social marketing content automation studio and unified AI gateway built on the open-source `new-api` gateway by QuantumNous (`https://github.com/omnimux-ai/omnimux-gateway` and `https://github.com/omnimux-ai/omnimux-client`, AGPL-3.0). End-user AI Agents connect across two execution tracks plus portable workflow Skills, using pay-per-generation credits (no subscription).

## Start here

### Choose the right track by host

| Track | Endpoint / Binary | Tools & Skills | Best fit |
| --- | --- | --- | --- |
| **Remote Hosted MCP** (default zero-install) | `https://omnimux.ai/api/mcp` (Streamable HTTP + OAuth 2.1 PKCE + DCR) | 14 typed tools across 7 `?toolsets=` groups, OAuth consent spend caps | **Claude Code**, **Codex**, **Cursor**, cloud IDEs, chat clients |
| **Local Stdio MCP** (`@omnimux/cli` `omnimux mcp serve`) | Local Node >= 18 stdio JSON-RPC 2.0 | 18 curated domain tools across 8 default toolsets (preserving standalone `omnimux_assets_catalog`, `omnimux_assets_list`, `omnimux_assets_resolve`; `12` with `--read-only`, `--toolsets <csv>` allowlist such as `hosted` or comma-joined `...,hosted`, or `--surface full` for 97 leaves) + `omnimux://skills/*` resources | **WorkBuddy**, **Antigravity**, local file uploads, 8-platform MP4 downloads, bundled MCP skills |
| **CLI & Local Skills** (`@omnimux/cli`) | `omnimux` CLI (npm or standalone binary) | Direct shell commands (`discover/inspect/run`, `research video`, `tokens exec`, `doctor`) + 20 flat skills (`9 Core` + `11 Library`) | **OpenClaw**, **Hermes**, terminal automation, CI & scheduled jobs |

1. **Check existing setup first**: Reuse an existing authenticated Remote MCP connection if read checks succeed (`omnimux_account_info` / `omnimux_models_list`). For local CLI hosts, run `omnimux doctor` (or `omnimux doctor --offline`).
2. **Confirm target host environment**: Remote Streamable HTTP (`https://omnimux.ai/api/mcp`) requires zero local packages. Skills and Local Stdio MCP ship in `@omnimux/cli` (Node >= 18 or Bun); the standalone installer binary from `install.sh` / `install.ps1` does **not** bundle `skill/` unless `OMNIMUX_SKILL_SOURCE` points to a source checkout. If the current environment cannot run `npm` or local shells, prefer Remote MCP or give the user the exact commands for their host machine.
3. **Detect pure setup vs task-driven request**:
   - **Setup only**: connect Remote MCP via OAuth 2.1 PKCE (with workspace/scope selection) OR install `@omnimux/cli`, run the split browser login flow, and verify with read-only checks.
   - **Concrete creative/research task**: ensure auth passes, then read and follow the matching skill (`omnimux-research`, `omnimux-influencer`, `omnimux-social`, `recreate-viral-video`, `video-analysis`, `video-creation`, `image-creation`, or `slideshow-creation`).
4. **Never expose secrets or misuse `OMNIMUX_ACCESS_TOKEN`**:
   - `OMNIMUX_ACCESS_TOKEN` stores the **account Personal Access Token** (used alongside `OMNIMUX_USER_ID`), managed automatically by `omnimux login`. Remote MCP uses OAuth 2.1 tokens in the host's credential store.
   - **Never** write an `sk-` API key into `OMNIMUX_ACCESS_TOKEN`, shell profiles, chat, or source files.
   - For CLI `/v1/*` model calls (`omnimux run`, `omnimux read`), configure a non-secret `default_token_id` (`omnimux config set default_token_id <id>`) so the CLI resolves the `sk-` key strictly in memory.

## Install & configure by host

Choose **Remote Hosted MCP** for zero-install OAuth 2.1 access, or install `@omnimux/cli` for Local Stdio MCP (`18` curated tools by default), direct shell commands, and flat local Skills (`~/.agents/skills/`). Inspect local integrations anytime with `omnimux setup check`.

```sh
omnimux setup check
```

### Claude Code

Default (zero-install Remote Streamable HTTP + OAuth 2.1):

```sh
claude mcp add --transport http --scope user omnimux https://omnimux.ai/api/mcp
```

In an interactive Claude Code session, run `/mcp`, select `omnimux`, and approve OAuth access in the browser.

Optional (Local Stdio 18 tools + local filesystem/MP4 extraction & `~/.claude/skills/<id>`):

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target claude
omnimux setup --host claude --dry-run
```

Add `--profile all` to install all 20 skills (default installs 9 Core skills). Restart Claude Code or start a new session to reload local skills.

### Codex

Default (zero-install Remote Streamable HTTP + OAuth 2.1):

```sh
codex mcp add omnimux --url https://omnimux.ai/api/mcp
codex mcp login omnimux
codex mcp list
```

If the terminal has no local browser, run `codex mcp login omnimux --no-browser`.

Optional (Local Stdio 18 tools + `~/.codex/skills/<id>`):

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target codex
omnimux setup --host codex --dry-run
```

Start a new Codex session to discover updated local skills.

### Cursor

Default (zero-install Remote Streamable HTTP in `~/.cursor/mcp.json` or `.cursor/mcp.json`):

```json
{
  "mcpServers": {
    "omnimux": {
      "url": "https://omnimux.ai/api/mcp"
    }
  }
}
```

Sign in via the OAuth 2.1 prompt in Cursor **Customize -> MCP**.

Optional (Local Stdio 18 tools + `~/.cursor/skills/` + Antigravity/generic snippets):

```sh
npm install -g @omnimux/cli
omnimux skill install --dir ~/.cursor/skills
omnimux setup --host cursor --dry-run
omnimux setup --host antigravity --print-config
```

### WorkBuddy & Doubao Work

Default for WorkBuddy Desktop (Local Stdio MCP with 18 curated domain tools, safely below the 80-tool limit, plus bundled `omnimux://skills/*` resources):

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target workbuddy
omnimux setup --host workbuddy --dry-run
omnimux setup --host workbuddy --yes
```

For zero-install Remote Streamable HTTP instead (`https://omnimux.ai/api/mcp`), run:

```sh
npx -y @omnimux/cli setup --host workbuddy --transport http --dry-run
```

In Doubao Work / WorkBuddy UI when connecting remotely, add `https://omnimux.ai/api/mcp` and complete browser OAuth 2.1 consent.

### OpenClaw, Hermes & generic terminal Agents

Terminal-first hosts should install `@omnimux/cli` and flat sibling Skills:

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target auto
```

`--target auto` installs into `~/.agents/skills/<id>` and any detected host directories (`~/.claude/skills`, `~/.codex/skills`, `~/.workbuddy-ai/skills`). If a host stores skills elsewhere, pass `--dir <host-skills-directory>`:

```sh
omnimux skill install --dir <host-skills-directory>
```

Or install project-scoped skills inside a repository (`<repo>/.agents/skills/<id>`):

```sh
omnimux skill install --project
```

### Remote Hosted MCP Server (Streamable HTTP + OAuth 2.1)

For cloud IDEs and agent clients without a local Node shell, connect directly over Streamable HTTP:

- **URL**: `https://omnimux.ai/api/mcp`
- **Auth**: OAuth 2.1 with PKCE and Dynamic Client Registration (`/.well-known/oauth-protected-resource/api/mcp`) -> web consent UI at `https://omnimux.ai/oauth/consent` with selectable scopes, spend caps, and key binding (manage/revoke anytime in `https://omnimux.ai/security`)
- **Toolset slicing**: `https://omnimux.ai/api/mcp?toolsets=account,media,influencer,inspiration,social,research,relay`
- **Reference**: `https://omnimux.ai/mcp`, `https://omnimux.ai/mcp.md`, and `https://omnimux.ai/llms.txt`

### Local Stdio MCP Server

For hosts supporting local stdio MCP alongside `@omnimux/cli`:

```sh
omnimux mcp tools [--surface curated|full] [--toolsets <csv>] [--read-only]
omnimux mcp serve [--surface curated|full] [--toolsets <csv>] [--read-only]
```

`mcp serve` speaks stdio JSON-RPC 2.0, exposes **18 curated domain tools by default** (including standalone `omnimux_assets_catalog`, `omnimux_assets_list`, and `omnimux_assets_resolve`; `12` with `--read-only`, `--toolsets <csv>` allowlist selecting specific groups such as `hosted` or comma-joining `account,...,hosted`, or `--surface full` for 97 CLI leaves while still excluding secret-exposing token copy/apply/exec and interactive mutators), and serves packaged `omnimux://skills/<id>` Markdown resources while preserving `--yes` / `--dry-run` safety gates.

## Find public reference assets

Public catalog queries require no sign-in or generation.

Check `markets` in the catalog before requesting a language group with `omnimux assets list --market cn` or `--market non-cn`. MCP accepts the same `market` field. App visibility additionally requires explicit mobile approval. Check `omnimux schema assets.list` for client support, then run `omnimux assets catalog` to verify the target Gateway and discover its filters. Search with `omnimux assets list --usage scene --media-type image`. Keep the first page's version for subsequent pages with `--catalog-version`. Restart from page one if the catalog version changes.

For read-only MCP, start with `omnimux_assets_catalog` and `omnimux_assets_list`. Store the chosen `asset_id`, `revision`, `variant` and `usage`. Call `omnimux_assets_resolve` before reuse. If resolution fails, stop using the reference. Public search excludes personal uploads, products and community recommendations.

## Sign in (Agent split-flow)

Never run interactive `omnimux login` and block waiting inside a single non-interactive turn. Use the split device-code flow:

```sh
# Turn 1: issue flow_id and verification_url, then stop and ask user to approve in browser
omnimux login --no-wait --no-open

# Turn 2: after the user confirms browser authorization, finish storing credentials (0600 secrets.json)
omnimux login --resume <flow_id>
```

## Verify the setup

For **Remote Hosted MCP** connections, call read-only MCP tools `omnimux_account_info` and `omnimux_models_list` (zero credits) and confirm the connected workspace and limits.

For **CLI & Local Stdio MCP** hosts, run these read-only checks without echoing any credential values:

```sh
omnimux doctor
omnimux whoami
omnimux mcp tools
omnimux pricing
```

`omnimux doctor` confirms CLI channel (`npm` vs `binary`), non-secret config, credential presence (including flagging accidental `sk-` values in `OMNIMUX_ACCESS_TOKEN`), skill sync status (`0` drift), remote `/api/mcp` discovery, and gateway `/api/status` + `/api/user/self` verification.

## Skill profiles (Core vs Library)

- **Core profile (default, 9 skills)**:
  - `omnimux`: shared CLI hub (auth, `doctor`, `setup`, `mcp`, `discover`/`inspect`/`run`, `tokens`, `wallet`)
  - `omnimux-research`: 7-platform viral search, opening hook transcripts, comments, 8-platform MP4 extraction, webpage reader
  - `omnimux-influencer`: public catalog queries, `video inspect`, AI character design (`gpt-image-2.6`), 8-slot styling, 4K/video AI upscale, 2-step `recreate analyze|wait` + `seedance-2-5` video generation
  - `omnimux-social`: official TikTok direct (`tiktok_direct`) `seats`, `creator-info` + single-video / photo-carousel (`MEDIA_UPLOAD`) inbox drafts (`sent_to_inbox`) + public/cloud `inspiration` catalog & sharing
  - `recreate-viral-video`, `video-analysis`, `video-creation`, `image-creation`, `slideshow-creation`
- **Library profile (11 specialized methodology skills)**:
  - Install all 20 with `omnimux skill install --user --profile all`, or pick individually with `--only <id1,id2>` (`video-script-creation`, `video-prompt-generation`, `ugc-commerce-video-skill`, `video-storyboard`, `video-storyboard-planning`, `image-recreation`, `social-card`, `product-image-set`, `multi-angle-product-image`, `a-plus-content`, `infographic`).

## Use OmniMux safely (mandatory Agent rules)

1. **Discover and inspect before selecting models**: Call `omnimux discover -q <topic>` and `omnimux inspect <model>` (or `omnimux influencer options` / `taxonomy` / `templates` / `styles`) before proposing model IDs or parameters.
2. **Preview with `--dry-run` before paid writes**: Preview `omnimux run`, `omnimux read`, `omnimux files upload`, `omnimux influencer *.create`, `omnimux influencer recreate analyze`, `omnimux wallet redeem`, and `omnimux wallet topup` with `--dry-run` first.
3. **Honor `exit 10` (`error.type == "confirmation"`) and human-only payments**: Only pass `--yes` when the user has explicitly approved that exact action and risk. `wallet topup` returns a hosted checkout URL; never attempt automated payment in the terminal.
4. **Preserve idempotency keys across timeouts**: Keep `--request-id` (`influencer`) and `--idempotency-key` (`social post`) stable. On unknown outcomes, check `omnimux influencer request get <id>` or `omnimux runs get <task_id>` before ever retrying.
5. **Respect social publishing boundaries**: Official TikTok direct (`--provider tiktok_direct`) delivers video and photo-carousel drafts to the creator's TikTok inbox (`sent_to_inbox`; `zernio` is retired; mainland China platforms are not supported). Always inspect `omnimux social creator-info <account_id> --provider tiktok_direct` and get explicit user approval before calling `social post`.
6. **Never parse `error.message` prose**: Always branch on the Agent RPC JSON envelope (`ok`, `error.type`, `error.subtype`, `error.retryable`, `error.recovery`) and exit codes (`0` ok, `1` api, `2` config/auth, `3` usage, `4` network, `5` internal, `10` confirmation).
7. **Keep secret surfaces isolated**: Never read `~/.config/omnimux/secrets.json`, `.env` credentials, or clipboard contents after `omnimux tokens copy`.

## Reference links

- Human guides: `https://omnimux.ai/mcp`, `https://omnimux.ai/skills`, and `https://omnimux.ai/cli`
- Markdown discovery: `https://omnimux.ai/llms.txt`, `https://omnimux.ai/mcp.md`, `https://omnimux.ai/cli.md`, `https://omnimux.ai/skills.md`
- OpenAPI summary: `https://omnimux.ai/openapi.json`
- CLI source: `https://github.com/omnimux-ai/omnimux-gateway/tree/main/cli`
