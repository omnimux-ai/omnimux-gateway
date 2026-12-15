# OmniMux runtime binding — omnimux-social

See sibling skill `omnimux` (`docs/actions-social.md`) for full flags and compliance contracts.

## Quick workflow

```bash
# 1. Inspect social connection, seat quota & accounts
omnimux social status --pretty
omnimux social seats --pretty
omnimux social accounts --provider tiktok_direct --pretty
# If no account connected:
omnimux social connect --provider tiktok_direct --platform tiktok --no-open

# 2. Query live TikTok creator constraints before submitting anything
omnimux social creator-info <account_id> --provider tiktok_direct --pretty

# 3. Submit video draft after explicit user confirmation
omnimux social post \
  --provider tiktok_direct \
  --accounts <account_id> \
  --file ./video.mp4 \
  --title "Product showcase" \
  --is-aigc=true \
  --privacy-level SELF_ONLY \
  --idempotency-key tt-20261215-001

# 4. Submit photo carousel draft (MEDIA_UPLOAD)
omnimux social post \
  --provider tiktok_direct \
  --accounts <account_id> \
  --media "https://cdn.example.com/1.jpg,https://cdn.example.com/2.webp" \
  --title "Skincare Carousel" \
  --description "5 steps for winter hydration" \
  --photo-cover-index 0 \
  --is-aigc=true \
  --idempotency-key tt-carousel-20261215-001

# 5. Track delivery status (`sent_to_inbox` is normal for inbox drafts)
omnimux social post-status <post_id> --provider tiktok_direct --pretty

# 6. Inspiration catalog browsing & community sharing
omnimux inspiration status --pretty
omnimux inspiration categories --group=ecommerce --pretty
omnimux inspiration public --type=video --sort=hot --page-size=10 --pretty
omnimux inspiration list --page=1 --page-size=20 --pretty
omnimux inspiration item <inspiration_id> --pretty
omnimux inspiration tags --pretty
omnimux inspiration publish --category product-ads --title "Serum Ad" --prompt ./prompt.txt --media ./video.mp4
```

## Hard rules

- Always use `--provider tiktok_direct`; never pass retired `zernio`.
- Never claim TikTok upload is a scheduled auto-post or supports mainland China platforms.
- Never submit `social post` without prior `creator-info` inspection and explicit user approval.
