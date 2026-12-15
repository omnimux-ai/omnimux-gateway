# OmniMux runtime binding — infographic

Read sibling skill **`omnimux`** (`omnimux skill read omnimux`) for auth, `doctor`, `discover`/`inspect`/`run`, and secrets.

## Optional infographic generation

1. Methodology, layout plan, and prompt-only modes complete without paid API calls.
2. When the user explicitly requests generating an image (`generate-infographic`), inspect a healthy image model first, preview with `--dry-run`, and confirm paid execution:
   ```bash
   omnimux discover --family=image --pretty
   omnimux inspect <image-model-id> --pretty
   omnimux run <image-model-id> -i '{"prompt":"<infographic prompt>","n":1}' --dry-run
   omnimux run <image-model-id> -i '{"prompt":"<infographic prompt>","n":1}' -o ./infographic.json
   ```
3. Optional 4K clarity boost: `omnimux influencer upscale create --media-type image --image ./infographic.png --resolution 4K --request-id upscale-001 --yes`.

No admin endpoints. Never paste `sk-` keys into chat.
