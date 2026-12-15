# OmniMux runtime binding — slideshow-creation

Methodology, modes, and platform packs stay in `SKILL.md` and `references/`. This file is host runtime only.

## When to load

User wants multi-page **图文** (Xiaohongshu / Douyin photo / TikTok Photo Mode style): outline, copy pack, reference breakdown, diagnosis, or explicit page-image generation.

Always load sibling skill **`omnimux`** (`omnimux skill read omnimux`) for auth, `doctor`, `discover`/`run`, and secrets; load **`omnimux-social`** when submitting TikTok photo-carousel (`MEDIA_UPLOAD`) inbox drafts.

## CLI prerequisites

```bash
omnimux doctor
omnimux discover --family=image --pretty
omnimux read "<product_url>" --format=markdown
omnimux research search --platform=xhs --query="<keyword>" --limit=10 --pretty
```

Never expose `sk-` keys or set `OMNIMUX_ACCESS_TOKEN` to an `sk-` key. Use `omnimux run` (with `default_token_id` in-memory lookup) for image generation.

## Capability map

| User goal | Owner | Surface |
| --- | --- | --- |
| Outline / copy / reference breakdown / diagnosis | This skill | `SKILL.md` + `references/` |
| Product listing & competitor reference context | Research / Reader CLI | `omnimux read` / `omnimux research search` |
| Generate **page images** | Run CLI | `omnimux inspect <image-model>` -> `omnimux run <image-model> --dry-run` |
| Styled product/model slides or 4K upscale | Influencer CLI | `omnimux influencer styling create` / `upscale create --media-type image` |
| Send TikTok photo carousel inbox draft (`MEDIA_UPLOAD`) | Social CLI | `omnimux social post --provider tiktok_direct --photo-cover-index 0 ...` |
| Full carousel "template persist" | Out of scope for OmniMux CLI | Deliver images + copy pack (or TikTok inbox draft) |

## Optional image generation (after explicit user intent)

1. Finish methodology: page table + per-page visual direction + prompts.
2. Confirm paid generation with the user after running `--dry-run`.
3. Pick a healthy image model from `omnimux discover --family=image` and verify parameters via `omnimux inspect <image-model-id>`.
4. Generate one page at a time unless the model contract supports batches:

```bash
omnimux run <image-model-id> -i '{"prompt":"<page prompt>","n":1}' --dry-run
omnimux run <image-model-id> -i '{"prompt":"<page prompt>","n":1}' -o ./slide-1.json
```

## Optional TikTok Photo Mode draft upload (`tiktok_direct`)

Only when the user explicitly wants to push the finished slide images to a connected TikTok account:

1. Run `omnimux social creator-info <account_id> --provider tiktok_direct`.
2. Show account, `--title`, `--description`, `--photo-cover-index`, `--is-aigc`, and slide order for explicit approval.
3. Submit with a stable `--idempotency-key`:
   ```bash
   omnimux social post --provider tiktok_direct --accounts <account_id> \
     --file ./slide-1.png --file ./slide-2.png \
     --title "<title>" --description "<description>" --photo-cover-index 0 \
     --is-aigc=true --idempotency-key carousel-001
   ```
4. Report delivery as an inbox draft (`sent_to_inbox` when returned), never as a mainland-platform publish or scheduled post.

## Hard rules

- No admin endpoints.
- No claim of persisted host templates or mainland China platform publishing.
- Non-generation modes must not force image API calls.
- Prefer methodology completion over premature generation.
