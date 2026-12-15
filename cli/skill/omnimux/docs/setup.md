# Setup: installing, configuring, and diagnosing the `omnimux` CLI

All user-level actions in OmniMux skills run through the `omnimux` CLI. It is pure CommonJS JavaScript with zero runtime dependencies (Node >= 18 or Bun).

## Install

### Recommended for AI Agents & Skills (`npm` / `pnpm` / `bun`)

The npm package ships both the `omnimux` command and the full `skill/` pack tree (`omnimux skill install` requires `npm` or a source checkout):

```bash
npm install -g @omnimux/cli   # or: pnpm add -g @omnimux/cli  /  bun add -g @omnimux/cli
omnimux skill install --user --target auto
omnimux login
omnimux doctor
```

### Standalone Binary (CLI only — no bundled `skill/` tree)

If you only need the `omnimux` command without skills:

```bash
# macOS / Linux
curl -fsSL https://omnimux.ai/install.sh | bash

# Windows PowerShell
# powershell -c "irm https://omnimux.ai/install.ps1 | iex"
```

Binary assets: `https://github.com/omnimux-ai/omnimux-gateway/releases` (tags `cli-v*`).
If you already installed the standalone binary and later want skills, either install via `npm install -g @omnimux/cli` (making sure npm's global bin precedes `/usr/local/bin` or `~/.local/bin` on `PATH`) or point `OMNIMUX_SKILL_SOURCE=/path/to/omnimux-gateway/cli/skill` from a source checkout.

Verify:

```bash
omnimux --version
omnimux doctor --offline
```

## Multi-host Skill Installation

Each skill is installed as a flat sibling directory (`<root>/<skillId>/SKILL.md`) so Agents discover skills directly by `name` and `description`:

```bash
omnimux skill install --user                      # ~/.agents/skills/<id> (Core 9 skills)
omnimux skill install --user --target claude      # ~/.claude/skills/<id>
omnimux skill install --user --target codex       # ~/.codex/skills/<id>
omnimux skill install --user --target auto        # ~/.agents/skills + detected ~/.claude, ~/.codex, ~/.workbuddy-ai
omnimux skill install --user --target all         # ~/.agents/skills + ~/.claude/skills + ~/.codex/skills + ~/.workbuddy-ai/skills
omnimux skill install --dir /path/to/skills       # explicit custom directory
omnimux skill install --project                   # <repo>/.agents/skills/<id>
omnimux skill install --user --profile all        # install all 20 skills (Core + Library)
omnimux skill install --user --only a-plus-content,infographic
omnimux skill status
omnimux skill update
```

Default mode is `link` (symlinks track CLI upgrades). Use `--mode=copy` when a host cannot follow symlinks, then run `omnimux skill update` after CLI upgrades. Restart your AI agent after installing or updating skills.

## Authentication & Configuration

### Recommended: browser device-code login

```bash
omnimux login                 # interactive browser login (stores PAT + user_id in 0600 secrets.json)
omnimux login --no-open       # print URL only (headless / SSH)
omnimux login --no-wait       # Agent turn 1: returns flow_id + verification_url without blocking
omnimux login --resume <id>   # Agent turn 2: complete authorization after user confirms
omnimux login status --verify # verify stored credentials against /api/user/self
omnimux logout                # clear stored access token and user_id
```

Successful `login` replaces the account's system access token.

### Manual / CI overrides

Resolution priority: **flag > environment variable > config file > built-in default (`https://omnimux.ai`)**.

| Setting | Flag | Env var | Config command |
| --- | --- | --- | --- |
| Instance URL | `--base-url <url>` | `OMNIMUX_BASE_URL` | `omnimux config set base_url <url>` |
| User ID | — | `OMNIMUX_USER_ID` | `omnimux config set user_id <id>` |
| Account PAT | — | `OMNIMUX_ACCESS_TOKEN` | `omnimux config set access_token <pat>` |
| Default `/v1/*` Token ID | `--token-id <id>` | `OMNIMUX_DEFAULT_TOKEN_ID` | `omnimux config set default_token_id <id>` |
| Auto-update | `--no-auto-update` | `OMNIMUX_AUTO_UPDATE` | `omnimux config set auto_update true\|false` |

Important distinctions:
- **`OMNIMUX_ACCESS_TOKEN` is your account PAT (not an `sk-` API relay key)**, and requires `OMNIMUX_USER_ID` (`New-Api-User` header) for account endpoints. Do **not** put an `sk-` key into `OMNIMUX_ACCESS_TOKEN`.
- **`default_token_id`** is a non-secret numeric token ID from `omnimux tokens`. Setting it lets `omnimux run` and `omnimux read` fetch the corresponding `sk-` key strictly in memory without ever writing secrets to config or shell profiles.
- Stored credentials live in `~/.config/omnimux/secrets.json` (mode `0600`) on every platform; non-secret settings live in `~/.config/omnimux/config.json`.

## Diagnostics (`omnimux doctor`)

Run `omnimux doctor` (or `omnimux doctor --offline`) at any time to check:
- CLI version, runtime (Node/Bun), and install channel (`npm` / `binary` / `source`)
- Config status (`base_url`, `user_id`, `default_token_id`, `auto_update`)
- Auth metadata and accidental `sk-` misuse detection (without ever printing secrets)
- Skill source availability, installed target counts, and drift
- Gateway `/api/status` reachability and `/api/user/self` credential verification

## Updating the CLI

```bash
omnimux update --check    # check latest version without installing
omnimux update            # update via npm or release binary; syncs registered skills
omnimux upgrade           # alias for update
omnimux update --force    # reinstall even when versions match
```

Auto-update is enabled by default (throttled to at most once per 24h; never prints to stdout; skipped on `--dry-run` or `source` checkouts). Legacy `geminix.cc` hosts in `config.json` are automatically migrated to `https://omnimux.ai`.

## Output conventions

- **stdout**: JSON envelope `{ "ok": true, "data": ..., "meta": { "command", "cli_version", "contract_version" } }`. Pass `--pretty` for human inspection.
- **stderr**: JSON error envelope `{ "ok": false, "error": { "type", "subtype", "message", "hint?", "recovery?", "retryable" }, "meta": ... }`.
- Exit codes: `0` ok, `1` api, `2` config/auth, `3` usage, `4` network, `5` internal, `10` confirmation.
- `sk-` keys never touch stdout, stderr, logs, or saved output files.

## User-level endpoint reference

| Surface | Endpoints used | Commands |
| --- | --- | --- |
| Account & Auth | `POST /api/user/device/code`, `POST /api/user/device/token`, `GET /api/user/self`, `GET /api/user/self/groups`, `GET /api/user/models`, `GET /api/pricing`, `GET /api/status` | `login`, `whoami`, `balance`, `groups`, `models`, `pricing`, `doctor` |
| Discovery & Relay | `GET /api/perf-metrics/summary`, `GET /api/model_contract/:model`, `POST /v1/reader`, `POST /v1/*`, `POST /suno/*`, `GET /v1/tasks/:id(/artifacts)` | `discover`, `inspect`, `read`, `run`, `runs` |
| Files & Logs | `GET /api/v1/files/quota`, `POST /api/v1/files/upload/stream`, `POST /api/v1/files/upload/url`, `GET /api/task/self`, `GET /api/log/self(/stat)` | `files`, `runs` |
| Tokens | `GET /api/token/`, `POST /api/token/`, `GET /api/token/:id`, `PUT /api/token/`, `POST /api/token/:id/key` | `tokens` |
| Wallet | `GET /api/user/topup/info`, `GET /api/user/topup/self`, `POST /api/user/topup`, `POST /api/user/stripe/pay`, `GET /api/subscription/self`, `GET /api/subscription/plans` | `wallet` |
| Research | `POST /api/research/v1/transcript\|search\|channel\|comments\|video`, `GET /api/research/v1/media` | `research` |
| Influencer Studio | `GET /api/influencer/taxonomy\|presets\|explore\|styles`, `GET /api/reference-templates`, `/api/influencer/v1/*` | `influencer` |
| Social & Inspiration | `/api/social/v1/*`, `/api/inspiration/v1/*` | `social`, `inspiration` |

## MCP Server and Host Setup

```bash
omnimux mcp tools [--surface curated|full] [--toolsets <csv>] [--read-only]
omnimux mcp serve [--surface curated|full] [--toolsets <csv>] [--read-only]
omnimux setup check
omnimux setup --host claude|codex|cursor|workbuddy|antigravity|generic [--surface curated|full] [--toolsets <csv>] [--print-config|--dry-run|--yes]
```

- `mcp serve` runs a zero-dependency stdio JSON-RPC 2.0 server exposing **18 curated domain tools by default** (including standalone `omnimux_assets_catalog`, `omnimux_assets_list`, `omnimux_assets_resolve`) plus `omnimux://skills/<id>` resources, keeping host tool counts lean for 40/80-tool clients. Pass `--toolsets <csv>` to slice domains (including opt-in `hosted`), `--read-only` to hide mutating tools (`12` read-only tools), or `--surface full` for every exposed CLI leaf. Child execution preserves confirmation (`confirm_yes` / `--yes`) and secret redaction.
- `setup` never writes credentials to host files; `antigravity` emits a snippet unless `--config-file <path>` is passed explicitly.

This CLI contains zero admin endpoints (`test/no-admin.test.js`). For instance administration, switch to the `newapi` skill.
