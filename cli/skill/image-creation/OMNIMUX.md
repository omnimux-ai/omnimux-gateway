# OmniMux runtime binding — image-creation

Read sibling skill **`omnimux`** (`omnimux skill read omnimux`) for auth, `doctor`, `discover`/`inspect`/`run`, and secrets.

## Optional image generation & styling

1. Confirm explicit user generation intent first; methodology / prompt-only requests complete without calling paid APIs.
2. Inspect available models or studio styling options:
   ```bash
   omnimux doctor
   omnimux discover --family=image --pretty
   omnimux inspect <image-model-id> --pretty
   omnimux influencer templates list --slot scene --page-size 12
   ```
3. Preview with `--dry-run` and confirm paid runs before executing:
   - Generic `/v1/images/generations` via `omnimux run`:
     ```bash
     omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' --dry-run
     omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' -o ./image.json
     ```
   - Subject-preserving studio styling (8 reference slots incl. costume/pose/scene/style/accessory/furniture/animal/hair) or 4K upscale:
     ```bash
     omnimux influencer styling create --subject ./subject.png --template scene=<template_id>:default --request-id style-001 --yes
     omnimux influencer upscale create --media-type image --image ./draft.png --resolution 4K --request-id upscale-001 --yes
     ```

No admin endpoints. Never paste `sk-` keys into chat or `OMNIMUX_ACCESS_TOKEN`.
