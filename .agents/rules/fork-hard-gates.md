# Fork Hard Gates (Compact Always-On Summary)

Authoritative details remain in root `AGENTS.md` (which may truncate past 24 KB). Keep this summary under 4 KB.

## 1. Public Repository Boundary
- `omnimux-gateway` is public under AGPL-3.0. NEVER commit or cite private-repo URLs/names, production hostnames/IPs, SSH aliases, `/Users/` paths, `.reports/` paths, credentials, pricing ledgers, or channel-supplier names.
- Never put `.reports/` strings (even redacted) or supplier reseller terms into spec files or PR bodies.

## 2. Worktree & Local Guardrails
- Keep primary checkout on `main` clean. Always create a worktree via `./scripts/ops/worktree.sh new <task>` before editing tracked files.
- Never bypass `scripts/ops/guard-worktree.mjs` or `scripts/ops/guard-ui-design.mjs`.

## 3. Model Capability Contract DoD
- Always read `docs/model-governance/CONTRACT.md` before adding, updating, or reviewing a model spec or adaptor.
- **No private data in specs**: `docs/model-governance/specs/*.json` must not contain `routing`, supplier names, internal channel IDs, `ops`, or `.reports/` paths.
- **Verifiable `repo:` sources**: every `sources[].url` starting with `repo:` must point to an existing file in this repository and match `quote` verbatim.
- **Neutral `billing.notes`**: describe only official unit pricing and peak/off-peak rules; never hardcode mutable operational group slugs or discount ratios.
- **LLM thinking efforts**: `family: "llm"` with `deep_thinking` must check official thinking docs and declare `reasoning_efforts` + `default_reasoning_effort` with a verbatim official quote (or record the gap in `unknowns[]`).
- After editing specs, run `go run ./modelcontracts/gen`, `make model-contract-check`, and `node scripts/ops/check-supplier-names.mjs`.

## 4. PR, Review & Merge Queue Workflow
- Use `.agents/github/PR.md`, match the user's language in every filled answer, and check drafts with `node scripts/ops/check-pr-body.mjs --file <path> [--contract-changed]`.
- When contracts or public HTTP API payloads change, list the 4 cross-repo tracking items under `## Documentation impact` (affected pages, linked doc PR/task, current status, release verification criteria).
- Run independent review (`research` subagent) on the exact head commit SHA and final PR body before opening a PR; wait for CI/merge queue only via `node scripts/ops/pr-wait.mjs ...`.
