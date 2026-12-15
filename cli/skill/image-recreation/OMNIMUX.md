# OmniMux runtime binding — image-recreation

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` keys into chat.

## CLI discovery

```bash
omnimux doctor
omnimux discover --family=image --pretty
omnimux inspect <image-model-id> --pretty
omnimux influencer templates list --slot style --page-size 12
```

## Capability map

| Goal | Surface |
| --- | --- |
| Reference breakdown / safe adaptation / prompt packs | This skill (`SKILL.md`) |
| Generic image generation (`/v1/images/generations`) | `omnimux run <image-model-id> -i '{"prompt":"..."}' --dry-run` |
| Subject + reference-template styling / 4K upscale | `omnimux influencer styling create` / `upscale create --media-type image` |
| Upload local reference image for URL-based models | `omnimux files upload <path> --path=photos` |

## Optional generation

Only after explicit user intent. Confirm paid runs after `--dry-run`:

```bash
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' --dry-run
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' -o ./recreation.json
```

## Hard rules

- No admin endpoints.
- Do not invent host-only editor/workflow tools.
- Methodology completion is valid without generation.
