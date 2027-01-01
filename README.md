<div align="center">

<img src="./web/public/logo.png" alt="OmniMux" width="96" />

# OmniMux Gateway

**Open-source Go AI gateway, zero-leak Agent RPC CLI (`@omnimux/cli`), and citation-backed model capability contracts.**

*Forked from [QuantumNous/new-api](https://github.com/QuantumNous/new-api) (`v1.0.0-rc.44` base, 277+ commits of independent engineering additions).*

<p align="center">
  <strong>English</strong> |
  <a href="./README.zh_CN.md">简体中文</a>
</p>

<p align="center">
  <a href="./LICENSE">
    <img src="https://img.shields.io/github/license/omnimux-ai/omnimux-gateway?color=brightgreen" alt="AGPL-3.0 License">
  </a>
  <a href="https://www.npmjs.com/package/@omnimux/cli">
    <img src="https://img.shields.io/npm/v/@omnimux/cli?label=%40omnimux%2Fcli&color=blue" alt="@omnimux/cli on npm">
  </a>
  <a href="https://github.com/omnimux-ai/omnimux-gateway/actions/workflows/ci.yml">
    <img src="https://github.com/omnimux-ai/omnimux-gateway/actions/workflows/ci.yml/badge.svg" alt="CI Status">
  </a>
  <a href="https://github.com/omnimux-ai/omnimux-gateway/releases">
    <img src="https://img.shields.io/github/v/release/omnimux-ai/omnimux-gateway?include_prereleases&color=brightgreen" alt="Releases">
  </a>
</p>

<p align="center">
  <a href="#whats-different-from-new-api">What's Different</a> |
  <a href="#previews">Previews</a> |
  <a href="#quick-start-and-verify">Quick Start & Verify</a> |
  <a href="#capabilities-and-protocols">Capabilities</a> |
  <a href="#configuration-and-storage">Configuration</a> |
  <a href="#repository-map">Repository Map</a> |
  <a href="#open-source-scope-and-license">License & Attribution</a>
</p>

</div>

---

**OmniMux Gateway** is the open-source backend and CLI core of OmniMux, built in Go (Gin + GORM) with an embedded React 19 web console. It connects upstream LLM, image, video, audio, and async task providers behind unified APIs while keeping user access, token isolation, capability contracts, and billing accounting auditable in code.

<a id="whats-different-from-new-api"></a>

## Upstream Relationship and What's Different From `new-api`

This repository is a transparent downstream fork of [QuantumNous/new-api](https://github.com/QuantumNous/new-api), branched from `v1.0.0-rc.44` with **277+ commits** of independent engineering additions while preserving upstream protocol compatibility and AGPLv3 attribution.

| Component | Upstream `new-api` (`v1.0.0-rc.44`) | OmniMux Fork Additions | Source & Verification |
| --- | --- | --- | --- |
| **Zero-Leak Agent RPC CLI** | Web console and HTTP API only | User-level [`@omnimux/cli`](https://www.npmjs.com/package/@omnimux/cli) (`0.5.3`) with `contract_version: 1` JSON envelopes, typed exit codes, and strict key redaction (`sk-` keys never touch stdout/stderr) | [`cli/`](./cli/), [`ERROR_CONTRACT.md`](./cli/docs/ERROR_CONTRACT.md), [`no-admin.test.js`](./cli/test/no-admin.test.js) |
| **Citation-Backed Model Contracts** | Database pricing/model metadata without machine-checked vendor citations | **137 checked-in JSON specs** compiled into `contracts.json`: **98 generative AI model specs** (`llm`: 49, `video`: 25, `image`: 16, `audio`: 8; 79 `documented`, 19 `partial`) with quoted vendor excerpts and retrieval dates, plus **39 repo-traced `family: "data"` specs** (1 `documented`, 38 `partial`) | [`docs/model-governance/`](./docs/model-governance/), [`modelcontracts/`](./modelcontracts/), [`claude-opus-4-6.json`](./docs/model-governance/specs/claude-opus-4-6.json) |
| **Async JS Task Plugins** | Upstream `moejs` JS task plugin runtime ([Task Plugin API v1](./docs/plugin-api/v1.md)) | Extends the runtime with OmniMux additions and updates, including [`x-tweet-writer`](./plugins/tasks/x-tweet-writer/plugin.js) (native idempotency), [`typesafe`](./plugins/tasks/typesafe/plugin.js), and extended async media adaptors (`sora`, `kling`, `vidu`, `doubao`, `google`, `vertex-ai`, `alibaba`) | [`plugins/tasks/`](./plugins/tasks/), [`docs/plugin-api/v1.md`](./docs/plugin-api/v1.md) |
| **Billing & CI Engineering Guardrails** | Core Go/frontend CI | Checked quota math and saturation guards, CLI installer copy-parity check, `model-contract-gate` (projection + traceability + public-spec hygiene), and incremental `gitleaks` scanning | [`.github/workflows/ci.yml`](./.github/workflows/ci.yml), [`AGENTS.md`](./AGENTS.md) |

### Key Architectural Highlights

1. **Zero-Leak Agent CLI (`@omnimux/cli`)**
   - Designed so AI coding agents can inspect pricing, manage quotas, and inject credentials into configs or child commands without ever seeing raw `sk-` keys.
   - `omnimux tokens` and `tokens create` mask keys in output; `tokens copy` pipes the secret straight to the clipboard; `tokens apply <id> <file>` atomically replaces `__OMNIMUX_TOKEN_<id>__` placeholders on disk; `tokens exec <id> -- <cmd...>` substitutes `__OMNIMUX_TOKEN_<id>__` per `argv` element in-memory (without spawning a shell) and re-sanitizes child stdout/stderr.
   - `access_token` is stored separately in `~/.config/omnimux/secrets.json` (`0600`), never in `config.json`.
   - [`cli/test/no-admin.test.js`](./cli/test/no-admin.test.js) statically enforces that no admin route prefix enters the CLI package.
2. **Citation-Backed Model Capability Contracts**
   - Every generative model limit (context window, max output, reference images, durations, resolutions, MIME types) lives in [`docs/model-governance/specs/<model_id>.json`](./docs/model-governance/specs/) with `sources[]` containing the official URL, verbatim quote, and retrieval date.
   - Explicitly separates `null` meaning **vendor undisclosed** (recorded in `unknowns[]`) from **explicitly unlimited** (noted in `notes`, excluded from `unknowns[]`) — no guessed defaults.
   - Compiled via `go run ./modelcontracts/gen` into [`modelcontracts/contracts.json`](./modelcontracts/contracts.json) and enforced in CI by `GOWORK=off go test ./modelcontracts`, `scripts/ops/check-spec-traceability.mjs`, `scripts/ops/check-spec-hygiene.mjs`, and `contract-render-parity.test.ts` (bundled locally as `make model-contract-check`).

<a id="previews"></a>

## Terminal and Gate Previews

Captured from actual commands run against this checkout (`bun cli/src/bin.js schema tokens.exec --pretty`, `cli` security tests, `go test ./modelcontracts`, and the spec traceability/hygiene gates). Click either preview to inspect full size.

| Zero-leak Agent RPC CLI (`@omnimux/cli@0.5.3`) | Model capability contracts and CI gates (`137` specs) |
| --- | --- |
| [![CLI Agent RPC schema and zero-leak token tests](./assets/previews/cli-zero-leak-demo.svg)](./assets/previews/cli-zero-leak-demo.svg) | [![Model contract tests, traceability, hygiene gate, and quoted Claude Opus 4.6 spec](./assets/previews/model-contracts-gate.svg)](./assets/previews/model-contracts-gate.svg) |

<a id="quick-start-and-verify"></a>

## Quick Start and 60-Second Verification

### Path 1: Try `@omnimux/cli` (zero gateway deployment)

Install the published npm package (includes optional Agent skills; Node >= 18 or Bun):

```bash
npm install -g @omnimux/cli
omnimux pricing --pretty      # public model price list, no token required
omnimux schema                # inspect Agent RPC command schema
```

Or install the standalone binary (macOS / Linux; omits optional Agent skills):

```bash
curl -fsSL https://omnimux.ai/install.sh | bash
```

- **Target instance**: Defaults to `https://omnimux.ai`. Point to any self-hosted instance with `--base-url <url>`, `OMNIMUX_BASE_URL`, or `omnimux config set base_url <url>`.
- **Auto-update disclosure**: On normal runs (outside `--dry-run`, `--version`, `update`/`upgrade`, and source checkouts), the CLI checks and runs self-update at most once per 24h before executing the command (5s fetch timeout; notices appear in `meta.notices.update` on `stdout` JSON, suppressible via `OMNIMUX_NO_UPDATE_NOTIFIER=1`). Disable auto-update permanently with `omnimux config set auto_update false`, via `export OMNIMUX_AUTO_UPDATE=0`, or per invocation with `--no-auto-update`. See [`cli/README.md`](./cli/README.md) for the full CLI manual.

### Path 2: Self-Host the Gateway with Docker Compose (source build)

The repository [`docker-compose.yml`](./docker-compose.yml) builds `omnimux-gateway` directly from [`Dockerfile`](./Dockerfile) (supporting both `linux/amd64` and `linux/arm64`) alongside PostgreSQL and Redis, with commented examples for MySQL and ClickHouse log storage.

```bash
git clone https://github.com/omnimux-ai/omnimux-gateway.git
cd omnimux-gateway
```

Before starting, edit [`docker-compose.yml`](./docker-compose.yml) to replace the example database/Redis passwords and set a persistent random `SESSION_SECRET` (`openssl rand -hex 32`). For HTTPS consoles, set `SESSION_COOKIE_SECURE=true` and `SESSION_COOKIE_TRUSTED_URL` to your exact HTTPS origin.

```bash
docker compose up --build -d
docker compose logs -f omnimux-gateway
```

Open `http://localhost:7001`, complete the initial setup wizard, create a channel and API key, and verify with `curl`:

```bash
curl --fail-with-body http://localhost:7001/v1/models \
  -H "Authorization: Bearer ${OMNIMUX_API_KEY}"
```

#### Build and run natively from source

Build the React console first (embedded into the Go binary via `web/dist`):

```bash
cd web
bun install --frozen-lockfile
bun run build
cd ..
go run .
```

In a second terminal for frontend development (proxies API requests to port `3000`):

```bash
cd web
bun run dev -- --port 5173
```

### Path 3: Run the Repo Verification Gates Locally

Verify the CLI security/contract tests and the model capability contract projection locally (installs frontend test deps for the contract parity check):

```bash
cd cli && bun test
cd ../web && bun install --frozen-lockfile
cd .. && make model-contract-check
```

<a id="capabilities-and-protocols"></a>

## Capabilities and Protocols

| Interface | Common Endpoints | Notes |
| --- | --- | --- |
| OpenAI Chat / Responses | `POST /v1/chat/completions`, `POST /v1/responses` | Streaming, tool calling, reasoning, multimodal inputs |
| Anthropic Messages | `POST /v1/messages` | Cross-protocol conversion via [RelayKit](./relaykit/README.md) |
| Gemini | `POST /v1beta/models/{model}:generateContent`, `POST /v1beta/models/{model}:streamGenerateContent` | Native and adapted model routing |
| Realtime / Responses WebSocket | `GET /v1/realtime`, `GET /v1/responses` | WebSocket upgrade (requires compatible upstream) |
| Images & Audio | `/v1/images/generations`, `/v1/images/edits`, `/v1/audio/speech`, `/v1/audio/transcriptions`, `/v1/audio/translations` | Sync and task-backed adaptors |
| Embeddings & Rerank | `POST /v1/embeddings`, `POST /v1/rerank` | Multi-provider routing |
| Async Task Plugins | `POST /v1/tasks/{pluginKey}`, `GET /v1/tasks/{taskId}` | Extensible JavaScript plugins via `moejs` |

- **Routing & Reliability**: Model mappings, weighted/prioritized channel selection, retries, channel affinity, and multi-key rotation.
- **Usage & Billing**: Quota pre-consumption/settlement, expression-based tiered pricing, cache accounting, and refund tracking on failed tasks.
- **Access Control**: Users, groups, fine-grained Casbin permissions, API key scoping, OAuth/OIDC, passkeys (WebAuthn), TOTP 2FA, and browser session controls.

<a id="configuration-and-storage"></a>

## Configuration and Storage

| Component | Supported Options |
| --- | --- |
| Main database | SQLite (default if `SQL_DSN` is unset), MySQL >= 5.7.8, PostgreSQL >= 9.6 |
| Separate log database | `LOG_SQL_DSN` (PostgreSQL, MySQL, or ClickHouse) |
| Cache | Optional Redis (`REDIS_CONN_STRING`) plus in-memory cache (required across multi-node instances for shared rate limits) |

| Key Variable | Purpose |
| --- | --- |
| `SQL_DSN` | Primary database DSN; omit to use SQLite |
| `LOG_SQL_DSN` | Optional separate log database DSN |
| `REDIS_CONN_STRING` | Redis connection string |
| `SESSION_SECRET` | Persistent session secret (must match across all nodes) |
| `CRYPTO_SECRET` | Defaults to `SESSION_SECRET`; must match across nodes sharing Redis |
| `SESSION_COOKIE_SECURE` | Set `true` behind HTTPS to enforce Secure cookies and strict origin checks |
| `SESSION_COOKIE_TRUSTED_URL` | Required exact comma-separated HTTPS origins when `SESSION_COOKIE_SECURE=true` |
| `TRUSTED_PROXIES` | Trusted reverse-proxy CIDRs/IPs, or `none` |

See [`./.env.example`](./.env.example) and [`./docs/authentication.md`](./docs/authentication.md) for the complete variable reference and multi-node session guidance.

### Public asset catalog

Use `GET /api/assets/v1/catalog`, `items`, `items/:id`, and `collections` for discovery. The desktop client can cache a complete `snapshot?surface=desktop`. Pin the response `version` for pagination and restart at page 1 on HTTP 409. Persist `asset_id`, `revision`, `variant`, and the intended `usage`. Call `POST /api/assets/v1/resolve` before use. The public surface selects a presentation and grants no private access.

For random browsing, send one optional `shuffle_seed` to `GET /api/assets/v1/items` (1–64 ASCII letters, digits, underscores or hyphens). Choose a new value when the gallery opens. Keep it along with the version, filters and page size when loading more. Omit it for catalog order. Searches with a nonblank `q` and curated `collection` lists keep their original order. Invalid or repeated seeds return HTTP 400. For App outfit browsing (`surface=app&usage=costume`), the catalog can give selected outfits three times the weight of regular outfits at each draw. This applies to requests with a seed and no search term or collection. If an outfit has `facets.app_browse_weight` equal to the string `"3"`, it has higher odds of appearing earlier in the shuffled results. Each outfit appears at most once and still has to match the filters. The weight is reserved for sorting and is excluded from facet filters and keyword matching.

The catalog reports visible `markets`. Filter `items` by `market=cn` or `market=non-cn`. Mobile requests (`surface=app`) only see assets explicitly assigned to the Chinese selection and approved for mobile, including collections, presets and resolved variants. Older unclassified packs count as `non-cn` and give the app an empty view. Translated titles and device location do not change this assignment.

By default the gateway uses its existing reference template pack. To enable managed releases, stage `asset-catalog/v1/releases/<sha256>.json` in the configured storage driver, initialize the independent cumulative `asset-catalog/v1/revocations.json` ledger (`{"schema":1,"revoked":[],"sources":[]}` on first publish only), then atomically publish `asset-catalog/v1/active.json` with `version`, `history` (previous hashes, newest first), and a cumulative `revoked` ID list. Set `ASSET_CATALOG_ENABLED=true` and allow additional trusted HTTPS media origins via comma-separated `ASSET_CATALOG_MEDIA_ORIGINS`. On the shared template CDN, keep public media under `/reference-templates/` or `/asset-catalog/`. Use a separate approved media origin for other public paths. A managed cold start requires a valid release. The gateway checks once a minute and keeps the last valid catalog if an ordinary update fails. If a new withdrawal cannot be evaluated, managed reads pause until the gateway can verify its sources. Each pointer and ledger has a 1 MiB limit. A snapshot can be up to 64 MiB. Include the cost of loading retained releases in cold-start tests. Keep historical releases and their immutable media available for pinned references. When revoking an ID, append it to the ledger with a nonempty `sources` array of retained release hashes (current and previous) before updating the pointer. Retain and extend these hashes on later publications. The ledger also blocks aliases and historical URLs when the pointer loses history. A hash in the ledger alone never authorizes access to a staged release. Keep the ledger intact on rollback and remove withdrawn objects from the CDN separately. The legacy `/api/reference-templates` endpoint projects compatible web items.

### Influencer work captions

The authenticated app can call **GET** `/api/influencer/v1/tasks/:task_id/caption` when opening a completed video. The response contains only `data.can_generate`. Eligibility requires an official Douyin or Xiaohongshu app template with a verified original description, or a saved draft with that verified source. Missing originals, personal uploads and ambiguous references are ineligible. This lookup makes no model call.

An explicit **POST** to the same path takes `request_id` and an optional `previous_revision`, then returns `data.caption` and `data.revision`. Omit the revision to recover an existing first draft or request one when absent. To get another draft, send a new request ID and the revision on screen. Replays do not repeat a model call. A stale revision or an in-progress rewrite returns HTTP 409. An ineligible work returns HTTP 422. Task payloads and the public template catalog omit original text. Operator-side configuration is required before the rewrite is available.

<a id="repository-map"></a>

## Repository Map

| Path | Responsibility |
| --- | --- |
| [`cli/`](./cli/) | `@omnimux/cli` Agent RPC CLI, zero-leak token helpers, and bundled Agent skills |
| [`docs/model-governance/`](./docs/model-governance/) | Model capability specs (`specs/*.json`) and [`CONTRACT.md`](./docs/model-governance/CONTRACT.md) |
| [`modelcontracts/`](./modelcontracts/) | Go generator and compiled [`contracts.json`](./modelcontracts/contracts.json) |
| [`plugins/tasks/`](./plugins/tasks/) | JavaScript async task plugins ([`Task Plugin API v1`](./docs/plugin-api/v1.md)) |
| [`router/`](./router/), [`middleware/`](./middleware/), [`controller/`](./controller/) | Gin routes, auth/Casbin checks, and management/relay handlers |
| [`relay/`](./relay/), [`service/`](./service/), [`model/`](./model/) | Upstream adaptors, quota settlement, and GORM persistence |
| [`relaykit/`](./relaykit/README.md) | Standalone Go module for protocol DTOs and conversions (`GOWORK=off go build ./...`) |
| [`tokenkit/`](./tokenkit/README.md) | Standalone Go module for text/image token counting (`GOWORK=off go build ./...`) |
| [`web/`](./web/AGENTS.md) | React 19 + TypeScript + Rsbuild + Tailwind CSS 4 web console and landing pages |
| [`electron/`](./electron/README.md) | Desktop wrapper packaging |

Read [`AGENTS.md`](./AGENTS.md) before contributing. Issues and pull requests are tracked at [omnimux-ai/omnimux-gateway/issues](https://github.com/omnimux-ai/omnimux-gateway/issues); private vulnerability disclosures go through [GitHub Security Advisories](./.github/SECURITY.md).

<a id="open-source-scope-and-license"></a>

## Open-Source Scope, Upstream Attribution, and License

- **Open-source scope**: Public source code in `omnimux-ai/omnimux-gateway` and `omnimux-ai/omnimux-client` is licensed under the [GNU Affero General Public License v3.0 (AGPL-3.0)](./LICENSE). The hosted service (`omnimux.ai`), including its production deployment scripts, channel credentials, pricing ledger, and user data, is not open source.
- **Upstream attribution (AGPLv3 Section 7)**:
  - Forked from [New API](https://github.com/QuantumNous/new-api) by QuantumNous and contributors (AGPL-3.0), which builds on [One API](https://github.com/songquanpeng/one-api) (MIT License).
  - Additional terms under AGPLv3 Section 7 apply. Modified versions must preserve the attribution notice `"Frontend design and development by New API contributors."` in appropriate legal notices and any prominent about, legal, footer, or attribution UI location, along with a visible link to `https://github.com/QuantumNous/new-api`.
- **Full legal notices**: See [`./LICENSE`](./LICENSE), [`./NOTICE`](./NOTICE), and [`./THIRD-PARTY-LICENSES.md`](./THIRD-PARTY-LICENSES.md).
