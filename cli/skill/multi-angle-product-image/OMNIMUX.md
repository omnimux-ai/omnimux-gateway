# OmniMux runtime binding — multi-angle-product-image

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` keys into chat.

## CLI discovery

```bash
omnimux doctor
omnimux discover --family=image --pretty
omnimux inspect <image-model-id> --pretty
```

## Capability map

| Goal | Surface |
| --- | --- |
| Multi-angle consistency plan / prompts / diagnosis | This skill (`SKILL.md`) |
| Upload product reference shots | `omnimux files upload ./sku-front.png --path=photos` |
| Image generation | `omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' --dry-run` |
| Resolution upscale (2K / 4K / 8K) | `omnimux influencer upscale create --media-type image --image ./shot.png --resolution 4K` |

## Optional generation

Only after explicit user intent. Confirm paid runs after `--dry-run`:

```bash
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' --dry-run
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' -o ./angle.json
```

## Hard rules

- No admin endpoints.
- Do not invent host-only editor/workflow tools.
- Methodology completion is valid without generation.
