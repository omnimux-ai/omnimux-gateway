# OmniMux runtime binding — recreate-viral-video

This file is **host runtime only**. Methodology, evidence grades, compliance, and output contracts remain in `SKILL.md` and `docs/`.

Product fit: turn reference / viral structure into an original plan for the user's product or topic, then optionally execute via OmniMux Research, Influencer Recreate, or generic model APIs.

## When to load this pack

1. User wants reference-video **safe adaptation** (structure transfer, not 1:1 copy).
2. Read pack root `SKILL.md`, then `docs/usage.md` as needed.
3. Pair with sibling skill **`omnimux`** (`omnimux skill read omnimux`) for auth, `doctor`, `discover`/`inspect`/`run`, and secret-safe execution, plus **`omnimux-research`** and **`omnimux-influencer`** when fetching links or generating studio videos.

Do **not** claim you watched a URL-only reference. Do **not** skip fit-grade and risk sections when the user asks for a full recreation plan.

## OmniMux CLI prerequisites

```bash
omnimux doctor            # check auth, skill sync, and gateway connectivity
omnimux discover -q video # find live video/image models with health & pricing
omnimux inspect <model>   # inspect model contract before paid runs
```

Never expose `sk-` keys or put `sk-` inside `OMNIMUX_ACCESS_TOKEN`. Configure a non-secret `default_token_id` (`omnimux config set default_token_id <id>`) so `omnimux run` and `omnimux read` resolve keys strictly in memory (or use `omnimux tokens exec` for custom external scripts).

## Capability map (methodology vs execution)

| User goal | Owner | Surface |
| --- | --- | --- |
| Fetch opening hooks, comments, or 8-platform MP4 reference | Research CLI | `omnimux research transcript\|comments\|video` |
| Fetch product landing page context | Reader CLI | `omnimux read <url> --format=markdown` |
| Structure breakdown, fit grade A–D, original script / storyboard / prompt pack | This pack | `SKILL.md` + `docs/` + `prompts/` + `schemas/` |
| Automated viral breakdown + prompt compile + 9:16 recreate | Influencer CLI | `omnimux influencer recreate analyze\|wait` -> `video create --mode recreate` |
| Submit custom **image** or **video** model generation | Run CLI | `omnimux discover` -> `omnimux inspect` -> `omnimux run <model> --dry-run` -> `omnimux run <model> -w 300 -o ./out.json` |
| Upload completed drafts to TikTok inbox | Social CLI | Sibling skill `omnimux-social` (`omnimux social post --provider tiktok_direct`) |

## Reference research & two-step recreation (when user provides links/media)

```bash
# 1. Inspect hooks, comments, or extract reference MP4 (with authorization)
omnimux research transcript "<url>" --head-sec=15 --pretty
omnimux research comments "<url>" --top=6 --pretty
omnimux research video "<url>" --quality=highest --output ./reference.mp4

# 2. Studio viral recreate (analyzes narrative structure without copying original frames)
omnimux influencer recreate analyze --video ./reference.mp4 --image ./product.jpg --image-tag hero --prompt "Adapt for my product" --dry-run
omnimux influencer recreate analyze --video ./reference.mp4 --image ./product.jpg --image-tag hero --prompt "Adapt for my product"
omnimux influencer recreate wait <analysis_task_id> --timeout 600
omnimux influencer video create --mode recreate --image ./product.jpg --duration-sec <duration_sec> --prompt "<compiled_prompt>" --request-id recreate-001 --yes
omnimux influencer task wait <task_id> --timeout 600
omnimux influencer task download <task_id> --output ./recreated.mp4
```

## Custom model generation handoff (optional)

Only after the user explicitly wants custom `/v1/*` generation (not methodology-only):

1. Finish methodology output (at least fit grade + original prompt / storyboard + negative constraints).
2. Run `omnimux discover -q <topic>` and `omnimux inspect <model>` to verify a healthy model and accepted fields.
3. Preview with `omnimux run <model> -i '<json>' --dry-run`.
4. Confirm paid / long-running execution with the user, then run `omnimux run <model> -i '<json>' -w 600 -o ./result.json` (retain `task_id` and check `omnimux runs get <task_id>` if interrupted).

## Hard rules

- Do not invent OmniMux admin or channel endpoints; this stack is **user-level** only.
- Do not hardcode a single upstream vendor or model ID as required for success.
- Do not treat an accepted `task_id` alone as finished delivery; wait or check `runs artifacts` / `influencer task download`.
- Prefer methodology completion over premature paid generation when inputs are weak.
