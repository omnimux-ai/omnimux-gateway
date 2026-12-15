# Actions: Social Ops (`omnimux social`) & Inspiration (`omnimux inspiration`)

## 1. Official TikTok Direct (`omnimux social`)

All active social commands use the official TikTok direct integration (`--provider tiktok_direct`). The legacy `zernio` proxy is retired and fails locally before any HTTP call.

Current product scope:
- The primary shipped workflow sends single-video or photo-carousel (`MEDIA_UPLOAD`) **inbox drafts** to a connected TikTok account for creator review and publishing inside the TikTok app (`sent_to_inbox` non-terminal status).
- Direct public publishing (`video.publish`) is gated by platform review and defaults to `SELF_ONLY` when enabled; do not promise scheduled posting or TikTok Shop cart attachment.

### Workflow

```bash
# 1. Inspect service status and connected accounts
omnimux social status --pretty
omnimux social accounts --provider tiktok_direct --pretty

# 2. Connect a TikTok account if missing (opens browser OAuth)
omnimux social connect --provider tiktok_direct --platform tiktok --no-open

# 3. Always inspect live creator capabilities and privacy constraints before posting
omnimux social creator-info <account_id> --provider tiktok_direct --pretty

# 4. Upload local media first (optional; `social post --file` also uploads automatically)
omnimux social media upload ./video.mp4

# 5. Submit after explicit user approval (keep a stable --idempotency-key!)
# Single video:
omnimux social post \
  --provider tiktok_direct \
  --accounts <account_id> \
  --file ./video.mp4 \
  --title "Skincare routine demo" \
  --is-aigc=true \
  --privacy-level SELF_ONLY \
  --idempotency-key post-20261215-001

# Photo carousel draft (MEDIA_UPLOAD):
omnimux social post \
  --provider tiktok_direct \
  --accounts <account_id> \
  --media "https://cdn.example.com/slide1.jpg,https://cdn.example.com/slide2.webp" \
  --title "Spring Lookbook" \
  --description "5 steps for glowing skin" \
  --photo-cover-index 0 \
  --is-aigc=true \
  --idempotency-key carousel-20261215-001

# 6. Check delivery status
omnimux social post-status <post_id> --provider tiktok_direct --pretty
```

Safety rules:
- Always call `creator-info` and present the target account handle, title/caption, media count, privacy level, and `--is-aigc` flag for explicit user confirmation before `social post`.
- Reuse the exact `--idempotency-key` on timeout or unknown status; never submit a second post with a new key while status is unknown.

---

## 2. Inspiration Catalog & Sharing (`omnimux inspiration`)

`status`, `categories`, `public`, and `get` work without signing in (`auth: "base"`). `list`, `item`, `tags`, `publish`, and `share` require login (`auth: "full"`).

```bash
# Public health, categories, curated feed & share detail (no sign-in needed)
omnimux inspiration status --pretty
omnimux inspiration categories --group=ecommerce --pretty
omnimux inspiration public --type=video --sort=hot --page-size=10 --pretty
omnimux inspiration get <share_id> --pretty

# Cloud catalog queries & tags list (signed-in)
omnimux inspiration list --tags="product" --page=1 --page-size=20 --pretty
omnimux inspiration item <inspiration_id> --pretty
omnimux inspiration tags --pretty

# Publish local media (auto-uploads to gateway R2) + prompt file into a share link
omnimux inspiration publish \
  --category product-ads \
  --title "Studio bottle reveal" \
  --prompt ./prompt.txt \
  --media ./result.mp4 \
  --cover ./cover.jpg \
  --expire 3days

# Share an existing cloud inspiration item
omnimux inspiration share <inspiration_id> --expire forever
```
