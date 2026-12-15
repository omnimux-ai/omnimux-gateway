# OmniMux runtime binding — video-prompt-generation

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` into chat.

## CLI discovery

```bash
omnimux doctor
omnimux discover --family=video --pretty
omnimux inspect <video-model-id> --pretty
omnimux influencer styles list --kind motion
```

## Capability map

| Goal | Surface |
| --- | --- |
| Script/storyboard -> model prompt packs | This skill (`SKILL.md`) |
| Live model parameter contracts (`duration`, `aspect_ratio`, `resolution`) | `omnimux inspect <model>` / `omnimux influencer options` |
| Studio reference recreation / motion | `omnimux influencer recreate analyze` / `video create` |
| Generic `/v1/*` video or image generation | `omnimux run <model> -i '<json>' --dry-run` -> `omnimux run <model> ... -w 600` |

## Optional generation

Only after explicit user intent. Inspect the target model contract first, preview with `--dry-run`, and confirm paid runs before submitting:

```bash
omnimux run <video-model-id> --prompt "<prompt>" --dry-run
omnimux run <video-model-id> --prompt "<prompt>" -w 600 -o ./result.json
```

`task_id` alone is partial — check `omnimux runs get <task_id> --wait 300` and `omnimux runs artifacts <task_id>`. Follow **Long-running task UX** in `video-creation/OMNIMUX.md`.

## Hard rules

- No admin endpoints.
- Do not invent OmniMux/editor workflow tool names.
- Prompt-generation modes must not force API execution.
