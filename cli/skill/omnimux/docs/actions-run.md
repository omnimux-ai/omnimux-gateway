# Actions: Discovery, Model Invocation, Reader, Files, Runs, Voices & Wallet

Prefer **`discover` -> `inspect` -> `run --dry-run` -> `run`** over raw `curl` commands. These commands resolve your `sk-` API key strictly in memory and sanitize all outputs.

---

## 1. Model Discovery & Inspection (`discover`, `inspect`)

Search built-in CLI commands and live gateway models with measured health and pricing:

```bash
omnimux discover -q video --pretty
omnimux discover --family=image --limit=20 --pretty
omnimux discover -q tiktok --include-unavailable --models-only
omnimux inspect seedance-2-5 --pretty
omnimux inspect jina-reader-v1 --pretty
```

- `discover` filters out `outage` models by default (pass `-u` / `--include-unavailable` to include them).
- `inspect <model>` returns `operations`, `billing`, `groups`, `health`, and suggested CLI `examples`.

---

## 2. Webpage Reader (`omnimux read <url>`)

Extract any public webpage URL into clean Markdown or JSON via `/v1/reader` (`jina-reader-v1`):

```bash
omnimux read https://example.com/product --dry-run --pretty
omnimux read https://example.com/product --format=markdown --no-cache -o ./page.md
omnimux read https://example.com/product --target-selector="main" --with-links-summary --pretty
```

---

## 3. Generic Model Invocation (`omnimux run <model>`)

Invoke any `/v1/*` or `/suno/*` endpoint (`/v1/chat/completions`, `/v1/responses`, `/v1/images/generations`, `/v1/video/generations`, `/v1/videos`, `/v1/audio/speech`, `/v1/reader`, `/suno/submit/*`) without exposing an `sk-` key:

```bash
# Set a non-secret default token id once (optional; auto-selects active token if omitted)
omnimux config set default_token_id 42

# 1. Always preview payload offline first
omnimux run gpt-image-2.6 -i '{"prompt":"Minimalist studio product shot of glass serum bottle","n":1}' --dry-run

# 2. Submit and wait for async media tasks (-w/--wait up to 600s) and save output (-o)
omnimux run seedance-2-5 --prompt "Smooth dolly-in on skincare bottle" -w 300 -o ./result.json
omnimux run tts-1 --prompt "Welcome to our spring drop" -o ./voiceover.mp3
```

Notes:
- `run` queries `/api/model_contract/<model>` online to pick the canonical endpoint (`video_generations`, `openai_video`, `openai_image`, `openai_responses`, etc.) and automatically shapes `data`-family chat payloads.
- For binary responses (such as `/v1/audio/speech`), pass `-o <file>` so the binary audio is written directly to disk while stdout keeps a clean JSON envelope.

---

## 4. Files & Async Runs (`files`, `runs`)

```bash
# Gateway file storage
omnimux files quota --pretty
omnimux files upload ./product.png --path=photos --dry-run
omnimux files upload ./product.png --path=photos
omnimux files upload-url https://example.com/photo.jpg --path=photos

# Async task tracking & usage logs
omnimux runs list --status=IN_PROGRESS --page-size=20 --pretty
omnimux runs get <task_id> --wait 300 -o ./task.json
omnimux runs artifacts <task_id> --pretty
omnimux runs usage --model=seedance-2-5 --pretty
```

---

## 5. Voice Catalog (`omnimux voices`)

Search the embedded 68-voice Doubao TTS 3.0 (`seed-tts-3.0`) catalog offline (zero auth required):

```bash
omnimux voices --pretty
omnimux voices --scene=电商带货 --language=中文 --limit=10 --pretty
omnimux voices --query=Vivi --model=seed-tts-3.0 --pretty
```

---

## 6. Profile & Wallet (`whoami`, `wallet`)

```bash
omnimux whoami --pretty
omnimux wallet info --pretty
omnimux wallet history --page=1 --pretty
omnimux wallet plans --pretty
omnimux wallet subscriptions --pretty

# Redeem voucher or create hosted checkout URL (never pays automatically in terminal)
omnimux wallet redeem <CODE> --dry-run
omnimux wallet topup --amount=20 --dry-run
omnimux wallet topup --amount=20 --no-open
```

- Note: `wallet redeem` and `wallet topup` require a Personal Access Token granted `wallet:write` in the web console (browser device-login tokens grant read-only `wallet:read` + `usage:read` by default).
- Never pass payment cards or force checkout completion in the terminal; hand the returned `checkout_url` to the human user.
