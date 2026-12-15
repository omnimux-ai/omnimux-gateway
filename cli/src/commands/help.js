/**
 * omnimux help — usage overview (JSON envelope for Agents).
 */

const { listLeaves } = require("../lib/registry");

const HELP_TEXT = `omnimux — user-level CLI for OmniMux (new-api)

Usage: omnimux [--base-url <url>] [--pretty] <command> [args]

Commands:
  models                            List models available to you
  voices [--query=q] [--scene=s]    Search and list available voice timbres and IDs
  pricing                           Public model price list (no token needed)
  assets catalog|list|get|collections|resolve
                                    Search public assets and resolve a saved media revision
  groups                            Your groups and ratios
  balance                           Balance and usage
  tokens                            List API tokens (keys always masked)
  tokens create <name> [--group=g] [--quota=usd]
                                    Create a token (key is never shown)
  tokens switch-group <id> <group>  Move a token to another group
  tokens copy <id>                  Copy the real key to the clipboard (never shown)
  tokens apply <id> <file>          Inject the real key at __OMNIMUX_TOKEN_<id>__
  tokens exec <id> [--timeout=sec] -- <cmd...>
                                    Run a command with __OMNIMUX_TOKEN_<id>__ substituted
                                    (child timeout: 300s default)
  login [--no-open]                 Browser device-code login (stores access token)
  login --no-wait                   Start login; return flow_id (Agent split-flow)
  login --resume <flow_id>          Finish pending login
  login status [--verify]           Login/config status (no secrets)
  logout                            Clear stored access token and user_id
  scan-config <file>                Show a config file with secrets redacted (best-effort)
  config [status|get|set|unset]     View/set base_url, user_id, access_token, default_token_id, auto_update
  update [--check] [--force]        Self-update CLI (npm or binary); syncs registered skills
  upgrade                           Alias for update
  skill status|list                 Flat skill catalog + user/project/host installs + drift
  skill read <id>                   Read package SKILL.md (core skill embedded; full library in npm/source)
  skill install --user|--project|--dir <path> [--target=agents|claude|codex|workbuddy|auto|all] [--profile=core|all] [--mode=link|copy] [--only=id,...]
                                    Install package skills as flat sibling dirs (default: core profile)
  skill update [--user|--project|--dir <path>]
                                    Re-sync / migrate legacy whole-tree installs to flat layout
  skill uninstall --user|--project|--dir <path>
                                    Remove skill installs for a scope or directory
  doctor [--offline]                Check CLI channel, config, auth status, skills, and gateway health
  social status|seats|accounts|connect|disconnect|creator-info|media|post|post-status
                                    Social Ops (official TikTok direct via OmniMux)
  inspiration status|categories|public|get|list|item|tags|publish|share
                                    Browse public/cloud inspiration catalog & publish share links
  hosted status|skus|channels|channel|brand|post|batch|tasks|task|cancel|upload|buy|addon|renew|order
                                    Legacy hosted distribution channel commands (opt-in instances only)
  influencer taxonomy               Public character & styling attribute taxonomies (no token needed)
  influencer presets list|get       Public character presets (published + built-in, no token needed)
  influencer explore list|get       Public motion presets & community trends (no token needed)
  influencer templates list|get     Public reference templates across 8 styling slots (no token needed)
  influencer styles list|get        Public styling looks & motion visual styles (no token needed)
  influencer options                Character choices, video specifications and availability
  influencer character create|list|get|multiview
                                    Create/reuse characters; optional multiview generation
  influencer styling create         Style portraits with templates, options, and prompts
  influencer upscale create         Upscale images or videos from URLs, files, or tasks
  influencer video create           Recreate a reference video using your character/images
  influencer video inspect          Inspect owned or public reference video metadata without billing
  influencer recreate analyze|get|wait
                                    Analyze reference video into a compiled recreate prompt
  influencer task list|get|wait|download
                                    Recover progress and download a completed artifact
  influencer request get <id>       Restore a creation by its stable request ID
  discover [-q <kw>]                Search CLI commands and gateway models with health & pricing
  inspect <model>                   Inspect model contract, pricing, and measured health
  read <url> [--format=markdown]    Extract public webpage as Markdown/JSON via /v1/reader
  run <model> [-i '<json>']         Invoke /v1/* model endpoint (auto key, optional --wait)
  files quota|upload|upload-url     Inspect file quota or upload media assets
  runs list|get|artifacts|usage     List async tasks, poll/fetch artifacts, inspect usage logs
  whoami                            Signed-in profile, groups, quota USD & default_token_id
  wallet info|history|subscriptions|plans|redeem|topup
                                    Top-up options, vouchers, plans & hosted checkout URL
  research transcript <url>         Extract opening captions (hook) & timestamps (TikTok / YouTube)
  research search --platform=<p> --query=<q>
                                    Search yt | tt | rd | x | xhs | dy | ig with normalized metrics
  research channel --platform=<p> --handle=<h>
                                    Fetch creator recent works, engagement medians & duration split
  research comments <url>           Fetch top liked comments for TikTok / YouTube / Reddit URLs
  research video <url>              Extract playable/downloadable MP4 across wechat_channels, tiktok, douyin, xiaohongshu, kuaishou, instagram, x, or bilibili
  mcp serve|tools|remote [--surface curated|full] [--toolsets <csv>] [--read-only]
                                    Run stdio MCP server (18 curated tools default) or inspect /api/mcp
  setup [check|--host <name>] [--transport stdio|http] [--surface curated|full] [--toolsets <csv>]
                                    Inspect hosts and generate stdio/http MCP + Skill config
  schema [leaf]                     Machine-readable command catalog
  help                              This help

Global flags:
  --base-url <url>   Instance URL (overrides OMNIMUX_BASE_URL and config file)
  --pretty           Human-readable indented JSON
  --no-open          Do not open a browser (login only)
  --no-wait          Login: return immediately with flow_id
  --resume <id>      Login: resume pending flow
  --verify           login status: verify token against API
  --dry-run          Preview side effects when supported (fail-closed otherwise)
  --yes              Confirm high-risk writes
  --read-only        Expose only read-only tools/configs (mcp serve / mcp tools / setup)
  --surface <mode>   MCP stdio tool surface: curated (default, 18 tools) | full
  --toolsets <csv>   Filter MCP tools by comma-separated toolsets (mcp / setup)
  --print-config     Print host MCP config snippet without writing files (setup)
  --check            Report only for update (no install)
  --force            Reinstall latest even if already up to date (update)
  --user / --project Skill install scope
  --dir <path>       Custom skill install directory
  --target <host>    User skill host target: agents|claude|codex|workbuddy|auto|all
  --profile <tier>   Skill install profile: core (default) | all
  --offline          Skip online HTTP checks (doctor only)
  --mode=link|copy   Skill install mode (link keeps pace with CLI package upgrades)
  --no-auto-update   Skip background self-update for this invocation
  --version          Print version (JSON envelope)

Configuration (priority: flag > env > config file):
  base_url       --base-url | OMNIMUX_BASE_URL | omnimux config set base_url <url>
  user_id        OMNIMUX_USER_ID | omnimux config set user_id <id>
  default_token_id OMNIMUX_DEFAULT_TOKEN_ID | omnimux config set default_token_id <id>
                 (non-secret token id used for in-memory /v1/* key lookup)
  access_token   omnimux login | OMNIMUX_ACCESS_TOKEN | omnimux config set access_token <token>
                 (stored in ~/.config/omnimux/secrets.json mode 0600 on every platform)
  auto_update    --no-auto-update | OMNIMUX_AUTO_UPDATE | omnimux config set auto_update false
                 (default: true — background self-update at most once per 24h)

Output contract (Agent RPC):
  Success: stdout { "ok": true, "data": ..., "meta": { command, cli_version, contract_version } }
  Error:   stderr { "ok": false, "error": { type, subtype, message, ... }, "meta": ... }
  Branch on ok / error.type / exit code — never on message text.
  See cli/docs/ERROR_CONTRACT.md and omnimux schema.
  sk- keys are never printed to stdout/stderr by any command.
`;

async function run(ctx) {
  const commands = listLeaves().map((l) => ({
    name: l.name,
    description: l.description,
    auth: l.auth,
    risk: l.risk,
  }));
  const out = (ctx && ctx.out) || null;
  const payload = {
    usage: HELP_TEXT,
    commands,
  };
  if (out) out.ok(payload);
  else {
    const { printJson } = require("../lib/output");
    printJson(payload, (ctx && ctx.flags) || {});
  }
}

module.exports = { run, HELP_TEXT };
