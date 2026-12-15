# OmniMux runtime binding — video-storyboard-planning

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` into chat.

## CLI discovery

```bash
omnimux doctor
omnimux discover --family=video --pretty
omnimux discover --family=image --pretty
omnimux influencer options
```

## Capability map

| Goal | Surface |
| --- | --- |
| Deep storyboard / scene / continuity planning | This skill (`SKILL.md`) |
| Reference video breakdown (`recreate analyze`) | `omnimux influencer recreate analyze` / `omnimux research transcript\|video` |
| Storyboard stills, styling, or video clips | `omnimux run <model>` or `omnimux influencer` |

## Optional generation

Only after explicit user intent. Confirm paid / long-running runs after `--dry-run`:

```bash
omnimux inspect <video-model-id> --pretty
omnimux run <video-model-id> --prompt "<prompt>" --dry-run
omnimux run <video-model-id> --prompt "<prompt>" -w 600 -o ./result.json
```

`task_id` alone is partial — check `omnimux runs get <task_id> --wait 300` and `omnimux runs artifacts <task_id>`.

## Hard rules

- No admin endpoints.
- Do not invent OmniMux/editor workflow tool names.
- Storyboard planning modes must not force generation.
