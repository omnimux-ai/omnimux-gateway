# OmniMux runtime binding — omnimux-research

Methodology and guardrails live in `SKILL.md`. Always load sibling skill **`omnimux`** (`docs/actions-research.md`, `docs/actions-run.md`) for auth, `doctor`, and Agent RPC error handling.

## Prerequisites

```bash
omnimux doctor
omnimux schema research.video
```

## Quick command matrix

```bash
# 1. Search trending posts (yt | tt | rd | x | xhs | dy | ig)
omnimux research search --platform=tt --query="serum" --range=7d --sort=views --limit=20 --dry-run
omnimux research search --platform=tt --query="serum" --range=7d --sort=views --limit=20 --pretty

# 2. Creator baseline (yt | tt | x | dy | xhs | ig)
omnimux research channel --platform=yt --handle=@creator --limit=20 --pretty

# 3. Hook transcript & comments
omnimux research transcript "<video_url>" --head-sec=15 --pretty
omnimux research comments "<post_url>" --top=6 --pretty

# 4. Extract / download MP4 (wechat_channels | tiktok | douyin | xiaohongshu | kuaishou | instagram | x | bilibili)
omnimux research video "<video_url>" --quality=highest --dry-run
omnimux research video "<video_url>" --quality=highest --output ./reference.mp4

# 5. Webpage / product listing extraction
omnimux read "https://example.com/product" --format=markdown -o ./product.md
```

## Hard rules

- Never print raw tokens or `sk-` keys.
- Never overwrite existing local files without explicit `--overwrite`.
- Surface `cost_usd`, `source_tier`, and `warnings` honestly when present in CLI output.
