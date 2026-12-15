# OmniMux Runtime Adapter (Remote MCP)

This skill is running in an MCP plugin host without requiring a local `@omnimux/cli` shell. Preserve the methodology, evidence requirements, and output contracts from sibling `SKILL.md` and `docs/`, and map runtime actions to OmniMux MCP tools:

- **Account & Balance**: `omnimux_account_info`, `omnimux_usage_logs`
- **Model Catalog & Dry-Run Quotes**: `omnimux_models_list`, `omnimux_estimate_cost`
- **Media Upload**: Run `python3 ../omnimux-mcp/scripts/upload_omnimux_file.py inspect <file>`, call `omnimux_file_upload(action="presign")`, run `upload_omnimux_file.py put`, then call `omnimux_file_upload(action="confirm")` (or use `omnimux_file_upload(action="from_url")` for public HTTPS URLs)
- **Creator & Video Research**: `omnimux_research` (supports `dry_run=true`; actions `transcript`, `search`, `channel`, `comments`, `video` across `yt`, `tt`, `rd`, `x`, `xhs`, `dy`, `ig`)
- **AI Influencer Studio**: `omnimux_influencer_assets`, `omnimux_influencer_analyze`, `omnimux_influencer_create`
- **Generic Model / Task Relay**: `omnimux_relay_execute` (`mode`: `chat`, `responses`, `image`, `video`; uses grant's bound API token slot)
- **Async Status & Outputs**: `omnimux_task_get` (`kind`: `influencer_task`, `influencer_request`, `video_task`, `social_post`), then download finished URLs with `../omnimux-mcp/scripts/download_omnimux_results.py`
- **Community Inspiration & TikTok Drafts**: `omnimux_inspiration`, `omnimux_social_accounts`, `omnimux_social_post` (`provider="tiktok_direct"`, `confirm=true` required for `action="create"`)

Rules:
- Show credit estimates from `omnimux_estimate_cost` before running paid generation when significant credits are involved (`1 USD = 10 credits`).
- On `402 insufficient_balance`, retain the `draft_id` returned by the gateway so the user can resume cleanly after topping up at `/wallet`.
- Never fabricate admin operations or pass `sk-` keys into prompts or arguments.
