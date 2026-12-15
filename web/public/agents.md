# OmniMux CLI & Skills for AI Agents

Fetch the canonical guide at `https://omnimux.ai/agents.md` (`curl -fsSL https://omnimux.ai/agents.md`).

OmniMux ("Your Content Commerce Team") is an AI content-commerce system built on the open-source `new-api` gateway by QuantumNous (`https://github.com/omnimux-ai/omnimux-gateway` and `https://github.com/omnimux-ai/omnimux-client`, AGPL-3.0). End-user AI Agents interact with OmniMux through **`@omnimux/cli`** (`omnimux`) and its embedded **Skills**, using pay-per-generation credits (no subscription).

## Start here

1. **Check existing setup first**: Run `omnimux doctor` (or `omnimux doctor --offline`). If CLI, Core skills, and auth already pass against the intended instance (`https://omnimux.ai` by default), skip setup and go straight to the user's task.
2. **Confirm target host environment**: Skills ship inside the npm package `@omnimux/cli` (Node >= 18 or Bun). The standalone installer binary from `install.sh` / `install.ps1` does **not** bundle `skill/` unless `OMNIMUX_SKILL_SOURCE` points to a source checkout. If the current environment cannot run `npm` or local shells, give the user the exact commands for their host machine.
3. **Detect pure setup vs task-driven request**:
   - **Setup only**: install/update CLI + Core skills, run the split browser login flow, and verify with `omnimux doctor` + `omnimux whoami`.
   - **Concrete creative/research task**: ensure `omnimux doctor` passes, then read and follow the matching skill (`omnimux-research`, `omnimux-influencer`, `omnimux-social`, `recreate-viral-video`, `video-analysis`, `video-creation`, `image-creation`, or `slideshow-creation`).
4. **Never expose secrets or misuse `OMNIMUX_ACCESS_TOKEN`**:
   - `OMNIMUX_ACCESS_TOKEN` stores the **account Personal Access Token** (used alongside `OMNIMUX_USER_ID`), managed automatically by `omnimux login`.
   - **Never** write an `sk-` API key into `OMNIMUX_ACCESS_TOKEN`, shell profiles, chat, or source files.
   - For `/v1/*` model calls (`omnimux run`, `omnimux read`), configure a non-secret `default_token_id` (`omnimux config set default_token_id <id>`) so the CLI resolves the `sk-` key strictly in memory.

## Install & configure by host

All supported hosts install the same `@omnimux/cli` package, optionally configure the local stdio MCP server (`omnimux mcp serve`, exposing safe CLI tools and `omnimux://skills/*` resources), and install flat sibling skill directories (`SKILL.md` + `OMNIMUX.md`). Pick the matching host below, or inspect host integrations first with `omnimux setup check`:

```sh
omnimux setup check
```

### Claude Code

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target claude
# Optional: register local stdio MCP + skills via interactive host setup (preview first with --dry-run):
omnimux setup --host claude --dry-run
```

Skills land in `~/.claude/skills/<id>` (9 Core skills by default; add `--profile all` for all 20). Restart Claude Code or start a new session to reload skills, then authenticate and verify below.

### Codex

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target codex
# Optional: preview/configure local stdio MCP + skills:
omnimux setup --host codex --dry-run
```

Skills land in `~/.codex/skills/<id>`. Start a new Codex session to discover updated skills, then authenticate and verify below.

### OpenClaw & Hermes

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target auto
```

`--target auto` installs into `~/.agents/skills/<id>` and any detected host directories (`~/.claude/skills`, `~/.codex/skills`, `~/.workbuddy-ai/skills`). If a host stores skills elsewhere, pass `--dir <host-skills-directory>`:

```sh
omnimux skill install --dir <host-skills-directory>
```

### Cursor, Antigravity & generic terminal Agents

```sh
npm install -g @omnimux/cli
omnimux skill install --user
# Optional stdio MCP setup snippet / config:
omnimux setup --host cursor --dry-run
omnimux setup --host antigravity --print-config
```

Or install project-scoped skills inside a repository (`<repo>/.agents/skills/<id>`):

```sh
omnimux skill install --project
```

### WorkBuddy & Doubao Work

If your local WorkBuddy or Doubao environment provides a terminal with Node >= 18:

```sh
npm install -g @omnimux/cli
omnimux skill install --user --target workbuddy   # or --dir <host-skills-directory>
omnimux setup --host workbuddy --dry-run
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

`mcp serve` speaks stdio JSON-RPC 2.0, exposes **18 curated domain tools by default** (including standalone `omnimux_assets_catalog`, `omnimux_assets_list`, and `omnimux_assets_resolve`; `12` with `--read-only`, or opt into `--toolsets hosted` / `--surface full` for all CLI leaves while still excluding secret-exposing token copy/apply/exec and interactive mutators), and serves packaged `omnimux://skills/<id>` Markdown resources while preserving `--yes` / `--dry-run` safety gates.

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

Run these read-only checks and report the observed status without echoing any credential values:

```sh
omnimux doctor
omnimux whoami
omnimux pricing
```

`omnimux doctor` confirms CLI channel (`npm` vs `binary`), non-secret config, credential presence (including flagging accidental `sk-` values in `OMNIMUX_ACCESS_TOKEN`), skill sync status (`0` drift), and gateway `/api/status` + `/api/user/self` verification.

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
