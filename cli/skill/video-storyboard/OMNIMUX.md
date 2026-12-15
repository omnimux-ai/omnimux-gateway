# OmniMux runtime binding — video-storyboard

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` into chat.

## CLI discovery

```bash
omnimux doctor
omnimux discover --family=video --pretty
omnimux discover --family=image --pretty
omnimux influencer templates list --slot scene --page-size 12
```

## Capability map

| Goal | Surface |
| --- | --- |
| Shot list / lens table / storyboard planning | This skill (`SKILL.md`) |
| Storyboard frame stills or video clips | `omnimux discover` -> `omnimux inspect <model>` -> `omnimux run <model> --dry-run` |
| Character/scene styling or 9:16 recreate | `omnimux influencer styling create` / `recreate analyze` / `video create` |

## Optional generation

Only after explicit user intent. Confirm paid runs first:

```bash
omnimux run <image-model-id> -i '{"prompt":"<shot frame prompt>","n":1}' --dry-run
omnimux run <video-model-id> --prompt "<prompt>" -w 600 -o ./shot.json
```

`task_id` alone is partial — poll via `omnimux runs get <task_id> --wait 300` and fetch `omnimux runs artifacts <task_id>`.

## Hard rules

- No admin endpoints.
- Do not invent OmniMux/editor workflow tool names.
- Storyboard modes must not force generation.
