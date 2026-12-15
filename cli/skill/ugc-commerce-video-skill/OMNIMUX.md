# OmniMux runtime binding — ugc-commerce-video-skill

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Pair with **`omnimux-research`** for competitor hooks/comments and **`omnimux-influencer`** for AI character/styling/recreate execution. Never paste `sk-` into chat.

## CLI discovery & inputs

```bash
omnimux doctor
omnimux research transcript "<url>" --head-sec=15 --pretty
omnimux research comments "<url>" --top=6 --pretty
omnimux read "<product_url>" --format=markdown
omnimux voices --scene=电商带货 --limit=10 --pretty
omnimux influencer options
```

## Capability map

| Goal | Surface |
| --- | --- |
| UGC conversion scripts, hooks, shot briefs | This skill (`SKILL.md`) |
| Product page & competitor comment/hook mining | `omnimux read` / `omnimux research` |
| AI character, 8-slot product styling, video recreate (`seedance-2-5`), upscale | `omnimux influencer` (`character`, `styling`, `recreate`, `video`, `upscale`) |
| Generic `/v1/*` video / image / TTS generation | `omnimux discover` -> `omnimux inspect` -> `omnimux run <model> --dry-run` |

## Optional generation

Only after explicit user intent. Confirm paid / long-running runs before `--yes` or live `omnimux run`:

```bash
omnimux run <video-model-id> --prompt "<prompt>" --dry-run
omnimux run <video-model-id> --prompt "<prompt>" -w 600 -o ./result.json
```

`task_id` alone is partial — wait via `omnimux runs get <task_id> --wait 300` or `omnimux influencer task wait <task_id>`. Follow **Long-running task UX** in `video-creation/OMNIMUX.md`.

## Hard rules

- No admin endpoints.
- Do not invent OmniMux/editor workflow tool names.
- Analysis/script/storyboard modes must not force generation.
