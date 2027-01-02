# Fork Hard Gates (Compact Always-On Summary)

Authoritative details remain in root `AGENTS.md` (which may truncate past 24 KB). Keep this summary under 4 KB.

## 1. Public Repository Boundary
- `omnimux-gateway` is public under AGPL-3.0. NEVER commit or cite private-repo URLs/names, production hostnames/IPs, SSH aliases, `/Users/` paths, `.reports/` paths, credentials, pricing ledgers, or channel-supplier names.
- Never put `.reports/` strings (even redacted) or supplier reseller terms into spec files or PR bodies.

## 2. Worktree & Local Guardrails
- Keep primary checkout on `main` clean. Always create a worktree via `./scripts/ops/worktree.sh new <task> [base] [--type feat|fix|chore|docs|refactor]` before editing tracked files.
- Never bypass `scripts/ops/guard-worktree.mjs` (blocks primary tracked writes, branch switch, `commit`, non-`ff-only` `merge`, and pushes to `upstream`/`main`), `scripts/ops/guard-public-boundary.mjs` (blocks write/stage leaks and forbidden filenames), or `scripts/ops/guard-ui-design.mjs`.
- Close out merged worktrees only with `./scripts/ops/worktree.sh ship <task> --pr <num>`. Use `./scripts/ops/worktree.sh rescue-primary` if unexpected dirty changes block primary `main` sync.
- Frontend changes MUST pass the `#surfaces-fork` HTML demo gate before editing product UI and follow `.agents/rules/ui-copy-minimalism.md` for copy admission.

## 3. Model Capability Contract DoD
- Always read `docs/model-governance/CONTRACT.md` before adding, updating, or reviewing a model spec or adaptor.
- **No private data in specs**: `docs/model-governance/specs/*.json` must not contain `routing`, supplier names, internal channel IDs, `ops`, or `.reports/` paths.
- **Verifiable `repo:` sources**: every `sources[].url` starting with `repo:` must point to an existing file in this repository and match `quote` verbatim.
- **Neutral `billing.notes`**: describe only official unit pricing and peak/off-peak rules; never hardcode mutable operational group slugs or discount ratios.
- **LLM thinking efforts**: `family: "llm"` with `deep_thinking` must check official thinking docs and declare `reasoning_efforts` + `default_reasoning_effort` with a verbatim official quote (or record the gap in `unknowns[]`).
- After editing specs, run `go run ./modelcontracts/gen`, `make model-contract-check`, and `node scripts/ops/check-supplier-names.mjs`.
- **CN `Om` model naming**: Classify every contract model in `common/cn_model_compliance.json` (mirrored to `web/src/lib/cn-model-compliance.json`) using `Om <Core> <Ver>` display names and `om-*-cn` wire keys for overseas models; keep domestic models unchanged and run `node scripts/ops/check-cn-model-naming.mjs`.
- **Same-group capability homogeneity**: Every enabled channel in the same `(model, group)` must expose equivalent operations, protocol, and parameter bounds; `ProjectImageOperationForCapabilities` intersects strictly and `loadPricing{Image,Video}Operations` log divergence rather than widening by union. Adaptors must route by declared `image_capabilities` and reject unsupported parameters instead of silently dropping or rewriting them.

## 4. PR, Review & Auto-Merge Closeout
- Read `.agents/rules/lessons.md` before source edits or PR reviews.
- Draft PRs with `.agents/github/PR.md` in the user's language and validate via `node scripts/ops/check-pr-body.mjs --file <path> [--contract-changed]`.
- For contract or public HTTP API changes, fill the 4 cross-repo tracking items under `## Documentation impact`.
- Run clean-context independent review (`node scripts/ops/review-packet.mjs` + `research` subagent) bound to the exact final 40-char `head SHA`.
- Default hosted auto-merge (no second confirmation) once scope and applicable `#surfaces-fork` HTML demo are confirmed: open PR -> `node scripts/ops/pr-enqueue.mjs --pr <n> --head <sha> --auto --json` (arms SHA-bound native auto-merge / enqueues immediately if green and releases the session; merged worktrees auto-sweep on next `worktree.sh new`). Add `--wait` then run `./scripts/ops/worktree.sh ship <task> --pr <n>` only when immediate post-merge deploy/verification follows. Do NOT loop-requeue after Merge Queue ejection.
