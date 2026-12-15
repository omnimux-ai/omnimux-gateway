---
name: omnimux-mcp
description: Connect to OmniMux Remote Hosted MCP (/api/mcp) for pay-per-generation AI models, multi-platform creator research, AI influencer studio workflows, hosted media transfer, and TikTok official draft uploads.
---

# OmniMux MCP Hub

Use OmniMux over Streamable HTTP MCP (`/api/mcp`, authenticated with OAuth 2.1 + PKCE). All pricing uses pay-per-generation credits (`1 USD = 10 credits`; `50,000 raw quota = 1 credit`; no subscription required).

## Mandatory Safety Workflow

1. **Discover available models first**: Call `omnimux_models_list` to inspect active model IDs, groups, and pricing quotes permitted for the current grant.
2. **Estimate before paid runs**: Call `omnimux_estimate_cost` (or `dry_run=true` on `omnimux_research`) to check credit cost and single/daily OAuth spend caps. Save the returned `estimate_token` (single-use, 10-minute TTL) for the matching execution call.
3. **Resume smoothly on `402 insufficient_balance`**: When an operation returns `402` with a `draft_id` and `topup_url` (`/wallet`), ask the user to top up in the browser and resume by passing only `{"draft_id": "<id>"}` to the same tool.
4. **Poll async tasks cleanly**: Wait 2-5 seconds between `omnimux_task_get` calls until a terminal status (`succeeded`, `failed`, or `expired`).
5. **Social uploads require explicit confirmation**: `omnimux_social_accounts` and `omnimux_social_post` support official TikTok direct (`tiktok_direct`) draft uploads (`video.upload` inbox). Never call `action="create"` without `confirm=true` after user approval.
6. **Never handle raw credentials**: Never ask for, print, or store `sk-` API keys, cookies, or OAuth bearer secrets. Model relay calls execute through the grant's bound API token slot (`AllowIps` empty) inside the gateway.

## Local Media File Transfers

For local media files, never embed large base64 payloads inside JSON-RPC arguments. Use the bundled Python standard-library scripts:

```sh
# 1. Inspect local media metadata before calling omnimux_file_upload(action="presign")
python3 scripts/upload_omnimux_file.py inspect ./product.png

# 2. Save presign JSON to /tmp/presign.json, upload directly (zero auth headers, no redirects), then call omnimux_file_upload(action="confirm")
python3 scripts/upload_omnimux_file.py put /tmp/presign.json ./product.png

# 3. Save finished task result JSON to /tmp/result.json and download verified outputs to ./omnimux_output/<task_id>/
python3 scripts/download_omnimux_results.py /tmp/result.json --out-dir . --task-id <task_id>
```

## Discovery Links

- Remote MCP endpoint: `https://omnimux.ai/api/mcp`
- Optional toolset slicing: `https://omnimux.ai/api/mcp?toolsets=account,media,influencer,inspiration,social,research,relay`
- Markdown docs: `/llms.txt`, `/mcp.md`, `/agents.md`
