# OmniMux runtime binding — video-analysis

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`) for auth, `doctor`, `discover`/`run`, and secret rules, and **`omnimux-research`** for multi-platform research extraction. Never paste `sk-` keys or tokens into chat.

## CLI prerequisites

```bash
omnimux doctor
omnimux research transcript "<url>" --head-sec=15 --pretty
omnimux research comments "<url>" --top=6 --pretty
omnimux research search --platform=tt --query="<keyword>" --range=7d --pretty
omnimux research channel --platform=tt --handle="@creator" --pretty
omnimux research video "<url>" --quality=highest --dry-run
omnimux read "<product_url>" --format=markdown
```

## Capability map

| Goal | Surface |
| --- | --- |
| Hook transcripts, creator baselines, top comments, 8-platform MP4 metadata | `omnimux research ...` |
| Public product page extraction | `omnimux read <url>` |
| Scripts / analysis / storyboard / prompt packs | This skill (`SKILL.md`) |
| Studio recreate / motion video | `omnimux influencer recreate analyze` / `video create` |
| Generic `/v1/*` model calls | `omnimux discover` -> `omnimux inspect <model>` -> `omnimux run <model> --dry-run` |

## Optional generation

Only after explicit user intent. Confirm paid / long-running runs first:

```bash
omnimux discover --family=video --pretty
omnimux inspect <video-model-id> --pretty
omnimux run <video-model-id> --prompt "<prompt>" --dry-run
omnimux run <video-model-id> --prompt "<prompt>" -w 600 -o ./result.json
```

`task_id` alone is partial — poll via `omnimux runs get <task_id> --wait 300` or `omnimux runs artifacts <task_id>` until artifact URL or clear blocker.

## Hard rules

- No admin endpoints.
- Do not invent OmniMux/editor workflow tool names.
- Never claim to have watched a video from a raw URL alone without transcript/video extraction or user-provided breakdown.
- Analysis/script/storyboard modes must not force generation.
