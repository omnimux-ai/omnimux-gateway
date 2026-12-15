# Actions: Multi-platform Research (`omnimux research`)

`omnimux research` provides read-only social media research, opening hook transcription, comment mining, and MP4 video extraction. All five subcommands require login (`auth: "full"`), use non-retrying 90-second requests, and support server-side `--dry-run` preview.

## Subcommands overview

| Subcommand | Purpose | Supported platforms |
| --- | --- | --- |
| `research transcript <url>` | Opening captions (hook) & millisecond timestamps (`--asr-fallback` optional) | TikTok (`tt`), YouTube (`yt`) |
| `research search` | Trending posts search with normalized engagement metrics | `yt`, `tt`, `rd`, `x`, `xhs`, `dy`, `ig` |
| `research channel` | Creator recent works, engagement medians & duration split | `yt`, `tt`, `x`, `dy`, `xhs`, `ig` |
| `research comments <url>` | Top-liked audience comments | TikTok (`tt`), YouTube (`yt`), Reddit (`rd`) |
| `research video <url>` | Playable/downloadable MP4 extraction & streaming download | `wechat_channels`, `tiktok`, `douyin`, `xiaohongshu`, `kuaishou`, `instagram`, `x`, `bilibili` |

---

## 1. `research transcript <url>`

Extract the opening speech/captions and millisecond timestamps for hook analysis:

```bash
omnimux research transcript "https://www.tiktok.com/@creator/video/7000000000000000000" --head-sec=15 --head-chars=240 --dry-run
omnimux research transcript "https://www.tiktok.com/@creator/video/7000000000000000000" --head-sec=15 --lang=auto --pretty
# Enable paid opening-audio ASR fallback when platform captions are absent:
omnimux research transcript "https://www.tiktok.com/@creator/video/7000000000000000000" --asr-fallback --pretty
```

Key flags:
- `--head-sec=<1-120>` (default `15`)
- `--head-chars=<20-4000>` (default `240`)
- `--lang=<code|auto>` (default `auto`)
- `--asr-fallback` (enable head-only audio ASR fallback when captions are missing)

Response fields include `source_tier` (`web_direct` | `upstream_caption` | `asr_head` | `none`), `opening_text`, `segments`, and `cost_usd`.

---

## 2. `research search`

Search trending public posts with normalized engagement fields (`views`, `likes`, `comments`, `shares`, `collects`, `duration_sec`, `signals`):

```bash
omnimux research search --platform=tt --query="skincare serum" --range=7d --sort=views --limit=20 --dry-run
omnimux research search --platform=ig --query="ugc unboxing" --range=30d --sort=likes --limit=15 --pretty
omnimux research search --platform=rd --query="r/SkincareAddiction" --range=30d --pretty
```

Flags:
- `--platform` (required): `yt` | `tt` | `rd` | `x` | `xhs` | `dy` | `ig`
- `--query` / `-q` (required): keyword or Reddit subreddit (`r/...`)
- `--range`: `7d` (default) | `30d` | `all`
- `--sort`: `views` (default) | `likes` | `recent`
- `--limit`: `1-50` (default `20`)

---

## 3. `research channel`

Inspect a creator's recent posts and statistical baselines (`median_metric`, `max_metric`, `duration_split`):

```bash
omnimux research channel --platform=yt --handle=@creator --limit=20 --pretty
omnimux research channel --platform=x --handle=@creator --include-retweets --pretty
```

Flags:
- `--platform` (required): `yt` | `tt` | `x` | `dy` | `xhs` | `ig`
- `--handle` (required): creator handle or channel ID
- `--limit`: `1-50` (default `20`)
- `--include-retweets`: `x` only

---

## 4. `research comments <url>`

Fetch top liked comments to extract buyer objections, FAQs, and social-proof phrases:

```bash
omnimux research comments "https://www.tiktok.com/@creator/video/7000000000000000000" --limit=30 --top=6 --pretty
```

---

## 5. `research video <url>`

Extract playable/downloadable MP4 metadata and quality variants, or download cleanly via the gateway proxy (including streaming decryption for WeChat Channels):

```bash
omnimux research video "https://www.douyin.com/video/7000000000000000000" --quality=highest --dry-run
omnimux research video "https://weixin.qq.com/sph/example" --quality=highest --output ./reference.mp4
omnimux research video "https://www.bilibili.com/video/BV1xx411c7XD" --output ./clip.mp4 --overwrite
```

Flags:
- `--quality`: `highest` (default) | `default` | `<spec>` (e.g. `720p`)
- `--output <file>`: stream verified MP4 (verifies `ftyp` header, length <= 200 MiB, atomic temp file)
- `--overwrite`: explicitly allow overwriting an existing file

## Failure handling

- `api/unsupported_platform`: URL or platform is outside supported extractors — do not retry blindly.
- `api/rate_limited` (`retry_after_sec`): wait before retrying.
- `api/upstream_blocked` / `api/upstream_unavailable`: surface cleanly; verify URL is public and reachable.
- `api/insufficient_balance`: prompt user to top up (`omnimux wallet info` / `wallet topup`).
