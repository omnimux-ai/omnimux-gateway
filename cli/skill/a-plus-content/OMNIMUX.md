# OmniMux runtime binding — a-plus-content

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` keys into chat.

## CLI discovery

```bash
omnimux doctor
omnimux read "<product_url>" --format=markdown
omnimux discover --family=image --pretty
omnimux inspect <image-model-id> --pretty
```

## Capability map

| Goal | Surface |
| --- | --- |
| A+ / detail-page module plan, copy, visual prompts | This skill (`SKILL.md`) |
| Source product page extraction | `omnimux read <product_url>` |
| Local product asset upload | `omnimux files upload ./product.png --path=photos` |
| Module image generation & 4K upscale | `omnimux run <image-model-id>` / `omnimux influencer upscale create --media-type image` |

## Optional generation

Only after explicit user intent. Confirm paid runs after `--dry-run`:

```bash
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' --dry-run
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' -o ./aplus-module.json
```

## Hard rules

- No admin endpoints.
- Do not invent host-only editor/workflow tools.
- Methodology completion is valid without generation.
