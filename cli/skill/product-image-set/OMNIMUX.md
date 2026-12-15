# OmniMux runtime binding — product-image-set

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` keys into chat.

## CLI discovery

```bash
omnimux doctor
omnimux read "<product_url>" --format=markdown
omnimux discover --family=image --pretty
omnimux inspect <image-model-id> --pretty
omnimux influencer templates list --slot scene --page-size 12
```

## Capability map

| Goal | Surface |
| --- | --- |
| Listing image set planning / prompts / diagnosis | This skill (`SKILL.md`) |
| Product listing copy extraction | `omnimux read <product_url>` |
| Local product asset upload | `omnimux files upload ./product.png --path=photos` |
| Listing set generation / 8-slot studio styling / 4K upscale | `omnimux run <image-model-id>` or `omnimux influencer styling create` / `upscale create` |

## Optional generation

Only after explicit user intent. Confirm paid runs after `--dry-run`:

```bash
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' --dry-run
omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' -o ./listing-image.json
```

## Hard rules

- No admin endpoints.
- Do not invent host-only editor/workflow tools.
- Methodology completion is valid without generation.
