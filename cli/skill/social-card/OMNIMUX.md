# OmniMux runtime binding — social-card

Read sibling skill **`omnimux`** (`omnimux skill read omnimux`) for auth, `doctor`, `discover`/`inspect`/`run`, and secrets.

## Optional card background / asset generation

1. Methodology and non-rendered card copy/layout complete without paid API calls.
2. When the user explicitly requests AI image generation for card backgrounds or illustrations:
   ```bash
   omnimux doctor
   omnimux discover --family=image --pretty
   omnimux inspect <image-model-id> --pretty
   omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' --dry-run
   omnimux run <image-model-id> -i '{"prompt":"<prompt>","n":1}' -o ./card-bg.json
   ```
3. To send a finished card deck to a connected TikTok account as a photo-carousel inbox draft, pair with sibling skill **`omnimux-social`** (`omnimux social post --provider tiktok_direct`).

Confirm paid runs. No admin endpoints. Never paste `sk-` keys into chat.
