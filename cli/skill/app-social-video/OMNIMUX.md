# OmniMux runtime binding — app-social-video

This file is **host runtime only**. Methodology, monetization alignment rules, boost-trap audits, and output schemas remain in `SKILL.md`, `references/01..04-*.md`, and `schemas/app-social-video-plan.schema.json`.

Product fit: help external CLI agents turn verified mobile App/SaaS facts and real benchmarks into validated 1-core × 3–5-hook video plans or delayed-entry carousels, then optionally generate B-roll/audio/assets or upload drafts via OmniMux CLI.

## Prerequisites

```bash
omnimux doctor             # verify auth, skill sync, and gateway connectivity
omnimux discover -q video  # inspect healthy video/image/audio models and pricing
omnimux inspect <model>    # check exact parameter schema before paid runs
```

Never expose `sk-` keys or store `sk-` inside `OMNIMUX_ACCESS_TOKEN`. Configure a non-secret `default_token_id` so CLI calls resolve keys strictly in memory (or wrap custom scripts with `omnimux tokens exec`).

## Capability map (methodology vs CLI execution)

| Stage | Owner | Surface |
| --- | --- | --- |
| Read App landing page / store pricing | Reader CLI | `omnimux read <url> --format=markdown` |
| Benchmark search, opening hooks, comments, or authorized MP4 extract | Research CLI | `omnimux research search\|transcript\|comments\|video` |
| App DNA, paywall alignment, boost-trap audit, hook matrix & carousel spec | This pack | `SKILL.md` + `references/01..04-*.md` + `schemas/app-social-video-plan.schema.json` |
| Optional deterministic plan validation | Root helper | `node <skill_dir>/validate-app-social-plan.mjs --plan ./app-social-video-plan.json` |
| Optional B-roll / voiceover / poster generation | Run CLI | `omnimux discover` -> `omnimux inspect` -> `omnimux run <model> --dry-run` -> `omnimux run <model> -w 300 -o ./out.json` |
| Optional TikTok draft upload | Social CLI | Sibling skill `omnimux-social` (`omnimux social post --provider tiktok_direct`) |

## Example CLI flow (only when user requests tool execution)

```bash
# 1. Read public product page & gather 2-4 real benchmarks
omnimux read "https://example.com/app" --format=markdown
omnimux research transcript "<benchmark_url>" --head-sec=15 --pretty
omnimux research comments "<benchmark_url>" --top=6 --pretty

# 2. Validate plan before any paid generation
node <skill_dir>/validate-app-social-plan.mjs --plan ./app-social-video-plan.json --json

# 3. Optional dry-run preview before user-approved generation
omnimux run <model> -i '{"prompt":"Clean overhead hand holding phone, soft natural window light, no on-screen text"}' --request-id app-social-001 --dry-run
```

## Hard rules

- Do not invent OmniMux admin or channel endpoints; this pack is **user-level** only.
- Do not claim CLI possesses a local multi-track timeline editor or 60fps headless motion renderer; deliver validated plans and assets clearly for downstream editing.
- Do not hardcode a single upstream vendor or model ID as required for success.
- Use `--request-id` values between 8 and 128 characters (for example `app-social-001`).
- Prefer completing and validating the methodology plan before any paid generation call.
