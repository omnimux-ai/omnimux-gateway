/**
 * Command leaf registry — source of truth for schema / help / auth / risk.
 *
 * Each entry is a top-level command or a dotted leaf (e.g. tokens.create).
 */

/**
 * @typedef {"none"|"base"|"full"} AuthLevel
 * @typedef {"read"|"write"|"high-risk-write"} RiskLevel
 *
 * @typedef {object} LeafMeta
 * @property {string} name
 * @property {string} description
 * @property {AuthLevel} auth
 * @property {RiskLevel} risk
 * @property {boolean} dryRun
 * @property {{ name: string, type: string, required?: boolean, description?: string }[]} [args]
 * @property {{ name: string, type: string, required?: boolean, description?: string }[]} [flags]
 * @property {Record<string, any>} [output]
 * @property {string[]} [examples]
 */

/** @type {LeafMeta[]} */
const LEAVES = [
  {
    name: "models",
    description: "List models available to the current user",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: ["omnimux models"],
  },
  {
    name: "voices",
    description: "Search and list available voice timbres and IDs",
    auth: "none",
    risk: "read",
    dryRun: false,
    flags: [
      { name: "--query", type: "string", description: "Filter by name, display name, voice ID, or tag" },
      { name: "--scene", type: "string", description: "Filter by scene/category (e.g. 电商带货, 角色扮演)" },
      { name: "--language", type: "string", description: "Filter by language (e.g. 中文, 英文)" },
      { name: "--model", type: "string", description: "Filter by gateway model (e.g. seed-tts-3.0)" },
      { name: "--limit", type: "number", description: "Limit number of results returned" },
    ],
    examples: [
      "omnimux voices",
      "omnimux voices --query Vivi",
      "omnimux voices --scene 电商带货",
      "omnimux voices --model seed-tts-3.0",
    ],
  },
  {
    name: "pricing",
    description: "Public model price list (no access token)",
    auth: "base",
    risk: "read",
    dryRun: false,
    examples: ["omnimux pricing"],
  },
  {
    name: "groups",
    description: "List user groups and ratios",
    auth: "full",
    risk: "read",
    dryRun: false,
  },
  {
    name: "balance",
    description: "Show account balance and usage",
    auth: "full",
    risk: "read",
    dryRun: false,
  },
  {
    name: "tokens",
    description: "List API tokens (keys always masked)",
    auth: "full",
    risk: "read",
    dryRun: false,
  },
  {
    name: "tokens.create",
    description: "Create an API token (key never shown)",
    auth: "full",
    risk: "write",
    dryRun: true,
    flags: [
      { name: "group", type: "string", description: "Token group" },
      { name: "quota", type: "number", description: "Quota in USD" },
    ],
    examples: ["omnimux tokens create my-app --group=default"],
  },
  {
    name: "tokens.switch-group",
    description: "Move a token to another group",
    auth: "full",
    risk: "write",
    dryRun: true,
  },
  {
    name: "tokens.copy",
    description: "Copy the real key to the clipboard (never shown)",
    auth: "full",
    risk: "write",
    dryRun: false,
  },
  {
    name: "tokens.apply",
    description: "Inject the real key at a placeholder in a file",
    auth: "full",
    risk: "high-risk-write",
    dryRun: true,
  },
  {
    name: "tokens.exec",
    description: "Run a command with a token placeholder substituted",
    auth: "full",
    risk: "high-risk-write",
    dryRun: false,
  },
  {
    name: "login",
    description: "Device-code browser login (stores access token)",
    auth: "base",
    risk: "write",
    dryRun: false,
    flags: [
      { name: "no-open", type: "boolean" },
      { name: "no-wait", type: "boolean", description: "Return flow_id without polling" },
      { name: "resume", type: "string", description: "Resume pending flow_id" },
    ],
    examples: [
      "omnimux login --no-wait",
      "omnimux login --resume <flow_id>",
    ],
  },
  {
    name: "login.status",
    description: "Show login/config status without secrets",
    auth: "none",
    risk: "read",
    dryRun: false,
    flags: [{ name: "verify", type: "boolean", description: "Call API to verify token" }],
  },
  {
    name: "logout",
    description: "Clear stored access token and user_id",
    auth: "none",
    risk: "write",
    dryRun: false,
  },
  {
    name: "config",
    description: "View or set base_url, user_id, access_token, default_token_id, auto_update",
    auth: "none",
    risk: "write",
    dryRun: false,
  },
  {
    name: "scan-config",
    description: "Inspect a config file with secrets redacted (best-effort)",
    auth: "none",
    risk: "read",
    dryRun: false,
  },
  {
    name: "update",
    description: "Self-update CLI; sync registered skills",
    auth: "none",
    risk: "high-risk-write",
    dryRun: true,
    flags: [
      { name: "check", type: "boolean" },
      { name: "force", type: "boolean" },
    ],
  },
  {
    name: "skill",
    description: "Install, update, status, read for AI editor skills",
    auth: "none",
    risk: "write",
    dryRun: false,
  },
  {
    name: "skill.read",
    description: "Read package SKILL.md for a skill id (npm/source installs)",
    auth: "none",
    risk: "read",
    dryRun: false,
    examples: ["omnimux skill read omnimux"],
  },
  {
    name: "social",
    description: "Social Ops (official TikTok direct): connect accounts, query creator-info, upload media, publish drafts/posts",
    auth: "full",
    risk: "write",
    dryRun: false,
    flags: [
      {
        name: "provider",
        type: "string",
        description: "Official direct provider: tiktok_direct (required for accounts/connect/disconnect/post/post-status; default for creator-info; zernio is retired)",
      },
    ],
    examples: [
      "omnimux social accounts --provider=tiktok_direct",
      "omnimux social creator-info 12 --provider=tiktok_direct",
      "omnimux social post --provider=tiktok_direct --accounts 12 --media https://cdn.example.com/a.jpg --title 'Draft' --photo-cover-index 0 --is-aigc=false",
    ],
  },
  {
    name: "hosted",
    description: "Hosted distribution channels: status, channels, brand, publish, metrics",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: ["omnimux hosted status", "omnimux hosted channels"],
  },
  {
    name: "hosted.status",
    description: "Show hosted distribution gateway readiness and billing mode",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: ["omnimux hosted status"],
  },
  {
    name: "hosted.skus",
    description: "List available distribution channel SKUs, pricing, and stock",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: ["omnimux hosted skus"],
  },
  {
    name: "hosted.channels",
    description: "List owned distribution channels with status, readiness, and expiry",
    auth: "full",
    risk: "read",
    dryRun: false,
    flags: [{ name: "status", type: "string", description: "Filter by channel status (e.g. ready, active, warming_up)" }],
    examples: ["omnimux hosted channels", "omnimux hosted channels --status=ready"],
  },
  {
    name: "hosted.channel",
    description: "Get detailed status and brand configuration of a distribution channel",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: ["omnimux hosted channel 1"],
  },
  {
    name: "hosted.brand",
    description: "Configure channel branding (nickname, avatar, bio, landing site URL, keywords)",
    auth: "full",
    risk: "write",
    dryRun: true,
    flags: [
      { name: "nickname", type: "string", description: "Display nickname" },
      { name: "avatar", type: "string", description: "Avatar image URL" },
      { name: "bio", type: "string", description: "Bio profile text" },
      { name: "site", type: "string", description: "Bio link / destination landing page URL" },
      { name: "keywords", type: "string", description: "Comma-separated warmup/niche keywords" },
    ],
    examples: ["omnimux hosted brand 1 --bio='Official Brand Channel' --site='https://example.com'"],
  },
  {
    name: "hosted.post",
    description: "Submit content distribution task to a single channel",
    auth: "full",
    risk: "write",
    dryRun: true,
    flags: [
      { name: "channel", type: "number", required: true, description: "Channel ID" },
      { name: "media", type: "string", description: "Pre-hosted media URL" },
      { name: "file", type: "string", description: "Local video/image file path (auto-uploaded)" },
      { name: "caption", type: "string", description: "Post caption and hashtags" },
      { name: "scheduled-for", type: "string", description: "Scheduled Unix timestamp or ISO string" },
      { name: "idempotency-key", type: "string", description: "Client idempotency key" },
    ],
    examples: [
      "omnimux hosted post --channel=1 --media=https://cdn.example.com/v.mp4 --caption='New Drop #viral'",
      "omnimux hosted post --channel=1 --file=./promo.mp4 --caption='Exclusive launch'",
    ],
  },
  {
    name: "hosted.batch",
    description: "Batch distribute same content across multiple ready channels",
    auth: "full",
    risk: "write",
    dryRun: true,
    flags: [
      { name: "channels", type: "string", required: true, description: "Comma-separated channel IDs" },
      { name: "media", type: "string", description: "Pre-hosted media URL" },
      { name: "file", type: "string", description: "Local video/image file path (auto-uploaded)" },
      { name: "caption", type: "string", description: "Post caption" },
      { name: "scheduled-for", type: "string", description: "Scheduled Unix timestamp or ISO string" },
      { name: "idempotency-key", type: "string", description: "Client idempotency key" },
    ],
    examples: ["omnimux hosted batch --channels=1,2,3 --file=./promo.mp4 --caption='Matrix launch'"],
  },
  {
    name: "hosted.tasks",
    description: "List task history for a distribution channel",
    auth: "full",
    risk: "read",
    dryRun: false,
    flags: [{ name: "channel", type: "number", required: true, description: "Channel ID" }],
    examples: ["omnimux hosted tasks --channel=1"],
  },
  {
    name: "hosted.task",
    description: "Get task execution detail, error message, and distribution metrics receipt",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: ["omnimux hosted task 10"],
  },
  {
    name: "hosted.cancel",
    description: "Cancel a pending or queued distribution task",
    auth: "full",
    risk: "write",
    dryRun: true,
    examples: ["omnimux hosted cancel 10"],
  },
  {
    name: "hosted.upload",
    description: "Presign and upload local media asset to storage",
    auth: "full",
    risk: "write",
    dryRun: true,
    flags: [{ name: "content-type", type: "string", description: "Explicit MIME content type" }],
    examples: ["omnimux hosted upload ./video.mp4"],
  },
  {
    name: "hosted.buy",
    description: "Order new distribution channel seats (wallet subscription)",
    auth: "full",
    risk: "high-risk-write",
    dryRun: true,
    flags: [
      { name: "sku", type: "number", description: "SKU ID (default: 1 for TikTok US)" },
      { name: "quantity", type: "number", description: "Number of channel seats (default: 1)" },
      { name: "idempotency-key", type: "string", description: "Order idempotency key" },
    ],
    examples: ["omnimux hosted buy --sku=1 --quantity=2 --yes"],
  },
  {
    name: "hosted.addon",
    description: "Add seats to existing subscription with proration (quote or confirm)",
    auth: "full",
    risk: "high-risk-write",
    dryRun: true,
    flags: [
      { name: "sku", type: "number", description: "SKU ID" },
      { name: "quantity", type: "number", description: "Number of additional channel seats" },
      { name: "confirm", type: "boolean", description: "Confirm and charge wallet (omit to quote only)" },
      { name: "idempotency-key", type: "string", description: "Order idempotency key" },
    ],
    examples: [
      "omnimux hosted addon --sku=1 --quantity=1",
      "omnimux hosted addon --sku=1 --quantity=1 --confirm --yes",
    ],
  },
  {
    name: "hosted.renew",
    description: "Renew entire subscription for another billing cycle",
    auth: "full",
    risk: "high-risk-write",
    dryRun: true,
    flags: [
      { name: "sku", type: "number", description: "SKU ID" },
      { name: "idempotency-key", type: "string", description: "Order idempotency key" },
    ],
    examples: ["omnimux hosted renew --sku=1 --yes"],
  },
  {
    name: "hosted.order",
    description: "Get fulfillment progress and assigned channels for an order",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: ["omnimux hosted order 1"],
  },
  {
    name: "schema",
    description: "Machine-readable command catalog",
    auth: "none",
    risk: "read",
    dryRun: false,
    examples: ["omnimux schema", "omnimux schema tokens.create"],
  },
  {
    name: "help",
    description: "Usage overview (JSON envelope)",
    auth: "none",
    risk: "read",
    dryRun: false,
  },
];

// Creation commands reuse the account login; all billable submissions are explicit.
const influencerFlag = (name, type, description, required = false) => ({ name, type, description, ...(required ? { required: true } : {}) });
const creationCommon = [
  influencerFlag("--request-id", "string", "Stable 8-128 character creation identity; retain it for recovery"),
  influencerFlag("--input", "file", "JSON product fields; cannot overlap explicit creation fields"),
];
const paging = [influencerFlag("--page", "integer", "Page number (default 1)"), influencerFlag("--page-size", "integer", "Items per page, 1-100 (default 20)")];
LEAVES.push(
  { name: "influencer.options", description: "Read current character choices, media limits, video pairs and creation availability", auth: "full", risk: "read", dryRun: false, examples: ["omnimux influencer options"] },
  { name: "influencer.character.create", description: "Create a character sheet using account credits; returns acceptance, not delivered media", auth: "full", risk: "high-risk-write", dryRun: true, flags: [
    ...creationCommon, influencerFlag("--type", "string", "normal (default), freak, total, cats, dogs"),
    influencerFlag("--brief", "string", "Character description, maximum 4000 characters"),
    influencerFlag("--selection", "json", "Category-to-option-ID-array object from influencer options"),
    influencerFlag("--reference-image", "file-or-https", "Optional style image, maximum 5 MiB for local files"),
  ], examples: ["omnimux influencer character create --brief 'blue coat' --request-id character-001 --dry-run", "omnimux influencer character create --brief 'blue coat' --request-id character-001 --yes"] },
  { name: "influencer.character.list", description: "List your successful original reusable character sheets", auth: "full", risk: "read", dryRun: false, flags: paging, examples: ["omnimux influencer character list --page 1 --page-size 20"] },
  { name: "influencer.character.get", description: "Read one owned original character and its multiview relations", auth: "full", risk: "read", dryRun: false, examples: ["omnimux influencer character get <task_id>"] },
  { name: "influencer.character.multiview", description: "Generate an optional multiview sheet from a successful original character using account credits", auth: "full", risk: "high-risk-write", dryRun: true, flags: creationCommon, examples: ["omnimux influencer character multiview <task_id> --request-id views-001 --yes"] },
  { name: "influencer.video.create", description: "Recreate reference-video motion with a character or compiled prompt; consumes account credits", auth: "full", risk: "high-risk-write", dryRun: true, flags: [
    ...creationCommon, influencerFlag("--character", "string", "Owned successful original character task ID"),
    influencerFlag("--image", "file-or-https[]", "Repeat in order; first image is the main subject without --character; 1-30 total images, local maximum 5 MiB each"),
    influencerFlag("--video", "file-or-https", "Reference video for motion/replace, maximum 100 MiB locally; server inspects true duration (4-30s for motion, 5-30s for replace); disallowed for --mode recreate"),
    influencerFlag("--video-task", "string", "Owned successful video task instead of --video; disallowed for --mode recreate"),
    influencerFlag("--mode", "string", "motion (default), replace, or recreate; replace keeps source aspect, recreate takes compiled --prompt and --duration-sec"),
    influencerFlag("--resolution", "string", "480p, 720p (default), or 1080p"),
    influencerFlag("--aspect-ratio", "string", "16:9, 9:16, 1:1, 4:3, 3:4, or 21:9 (recreate supports 9:16 only); omitted is resolved from source by server"),
    influencerFlag("--prompt", "string", "Optional supplementary description for motion/replace, or required compiled prompt for --mode recreate (max 4000 chars)"),
    influencerFlag("--duration-sec", "integer", "Required for --mode recreate (5-30 integer seconds derived from recreate analysis); unsupported for motion/replace"),
  ], examples: [
    "omnimux influencer video create --character <task_id> --video reference.mp4 --request-id video-001 --dry-run",
    "omnimux influencer video create --character <task_id> --video reference.mp4 --request-id video-001 --yes",
    "omnimux influencer video create --mode recreate --image product.jpg --duration-sec 8 --prompt 'Reference image 1 ...' --request-id recreate-001 --yes",
  ] },
  { name: "influencer.recreate.analyze", description: "Analyze a reference video and reference images into a compiled viral-recreate prompt (async job; no video generation)", auth: "full", risk: "write", dryRun: true, flags: [
    influencerFlag("--video", "file-or-https", "Reference video, maximum 64 MiB locally (5-30 seconds)", true),
    influencerFlag("--image", "file-or-https[]", "Repeat in order; 1-30 reference images, local maximum 5 MiB each", true),
    influencerFlag("--image-tag", "string[]", "Optional role tags matching --image order (max 20 chars each)"),
    influencerFlag("--prompt", "string", "Optional creative intent for analysis, maximum 1200 characters"),
    influencerFlag("--resolution", "string", "480p, 720p (default), or 1080p"),
    influencerFlag("--input", "file", "JSON product fields; cannot overlap explicit flags"),
  ], examples: [
    "omnimux influencer recreate analyze --video ref.mp4 --image product.jpg --prompt 'Adapt for skincare bottle' --dry-run",
    "omnimux influencer recreate analyze --video ref.mp4 --image product.jpg --image-tag hero",
  ] },
  { name: "influencer.recreate.get", description: "Read an owned viral-recreate analysis job, including compiled prompt and breakdown", auth: "full", risk: "read", dryRun: false, examples: ["omnimux influencer recreate get <task_id>"] },
  { name: "influencer.recreate.wait", description: "Wait for a viral-recreate analysis job to finish and return the compiled prompt and breakdown", auth: "full", risk: "read", dryRun: false, flags: [influencerFlag("--timeout", "integer", "Maximum wait in seconds, default 600; 1-86400")], examples: ["omnimux influencer recreate wait <task_id> --timeout 600"] },
  { name: "influencer.task.list", description: "List your character, multiview and video generation history", auth: "full", risk: "read", dryRun: false, flags: [...paging, influencerFlag("--kind", "string", "character, multiview or video"), influencerFlag("--status", "string", "Normalized task status")], examples: ["omnimux influencer task list --kind video --status running"] },
  { name: "influencer.task.get", description: "Read an owned generation task, including failed or pending tasks", auth: "full", risk: "read", dryRun: false, examples: ["omnimux influencer task get <task_id>"] },
  { name: "influencer.task.wait", description: "Wait for actual generation success without resubmitting; timeout does not cancel the cloud task", auth: "full", risk: "read", dryRun: false, flags: [influencerFlag("--timeout", "integer", "Maximum wait in seconds, default 600; 1-86400")], examples: ["omnimux influencer task wait <task_id> --timeout 600"] },
  { name: "influencer.task.download", description: "Stream a verified owned artifact to a local file; signed links and credentials are never printed", auth: "full", risk: "read", dryRun: false, flags: [influencerFlag("--output", "file", "Destination file; parent directory must exist", true), influencerFlag("--overwrite", "boolean", "Explicitly permit replacing an existing file")], examples: ["omnimux influencer task download <task_id> --output ./result.mp4"] },
  { name: "influencer.request.get", description: "Recover the original generation by client request ID; never starts a new task", auth: "full", risk: "read", dryRun: false, examples: ["omnimux influencer request get video-001"] },
  {
    name: "research.transcript",
    description: "Extract opening captions (hook) and millisecond timestamps from TikTok or YouTube URLs",
    auth: "full",
    risk: "read",
    dryRun: true,
    dryRunMode: "server",
    args: [
      { name: "url", type: "string", required: true, description: "TikTok or YouTube video URL" },
    ],
    flags: [
      { name: "head-sec", type: "number", description: "Opening window in seconds (default 15, 1-120)" },
      { name: "head-chars", type: "number", description: "Maximum opening characters (default 240, 20-4000)" },
      { name: "lang", type: "string", description: "Preferred caption language or auto (default auto)" },
      { name: "asr-fallback", type: "boolean", description: "Enable paid head-only audio ASR fallback when no platform captions exist (default false)" },
    ],
    output: {
      fields: [
        "platform",
        "video_id",
        "url",
        "has_captions",
        "reason",
        "language",
        "source_tier",
        "opening_text",
        "segments",
        "full_text_chars",
        "cost_usd",
      ],
      source_tier_enum: ["web_direct", "upstream_caption", "asr_head", "none"],
    },
    examples: [
      "omnimux research transcript https://www.tiktok.com/@mason.automate/video/7717060767236902158 --pretty",
      "omnimux research transcript https://www.youtube.com/watch?v=dQw4w9WgXcQ --head-sec=15 --dry-run",
    ],
  },
  {
    name: "research.search",
    description: "Search public trending posts across yt, tt, rd, x, xhs, dy, and ig with normalized engagement fields",
    auth: "full",
    risk: "read",
    dryRun: true,
    dryRunMode: "server",
    flags: [
      { name: "platform", type: "string", required: true, description: "Target platform: yt | tt | rd | x | xhs | dy | ig" },
      { name: "query", type: "string", required: true, description: "Keyword query or Reddit subreddit (e.g. r/GeminiAI)" },
      { name: "range", type: "string", description: "Time window: 7d (default) | 30d | all" },
      { name: "sort", type: "string", description: "Sort order: views (default) | likes | recent" },
      { name: "limit", type: "number", description: "Maximum items to return (default 20, 1-50)" },
    ],
    output: {
      fields: ["platform", "query", "range", "sort", "items", "warnings", "cost_usd"],
      item_fields: [
        "platform",
        "id",
        "url",
        "title",
        "author_handle",
        "author_name",
        "published_at",
        "duration_sec",
        "views",
        "likes",
        "comments",
        "shares",
        "collects",
        "thumbnail_url",
        "signals",
      ],
    },
    examples: [
      "omnimux research search --platform=yt --query='Nano Banana' --range=30d --limit=10 --pretty",
      "omnimux research search --platform=dy --query='Nano Banana' --dry-run",
    ],
  },
  {
    name: "research.channel",
    description: "Fetch recent works for a creator handle or ID with engagement medians and duration split",
    auth: "full",
    risk: "read",
    dryRun: true,
    dryRunMode: "server",
    flags: [
      { name: "platform", type: "string", required: true, description: "Target platform: yt | tt | x | dy | xhs | ig" },
      { name: "handle", type: "string", required: true, description: "Creator handle or channel ID" },
      { name: "limit", type: "number", description: "Maximum items to return (default 20, 1-50)" },
      { name: "include-retweets", type: "boolean", description: "Include retweets when platform is x (default false)" },
    ],
    output: {
      fields: ["platform", "handle", "fallback_used", "items", "stats", "warnings", "cost_usd"],
      stats_fields: ["primary_metric", "count", "max_metric", "median_metric", "duration_split"],
    },
    examples: [
      "omnimux research channel --platform=yt --handle=@TheoreticallyMedia --limit=10 --pretty",
    ],
  },
  {
    name: "research.comments",
    description: "Fetch top liked comments for a TikTok, YouTube, or Reddit URL",
    auth: "full",
    risk: "read",
    dryRun: true,
    dryRunMode: "server",
    args: [
      { name: "url", type: "string", required: true, description: "TikTok, YouTube, or Reddit post URL" },
    ],
    flags: [
      { name: "limit", type: "number", description: "Candidate comments to fetch before ranking (default 20, 1-100)" },
      { name: "top", type: "number", description: "Top comments sorted by likes descending (default 6, 1-50)" },
    ],
    output: {
      fields: ["platform", "target_id", "url", "comments", "cost_usd"],
      comment_fields: ["comment_id", "author", "text", "likes", "reply_count", "published_at"],
    },
    examples: [
      "omnimux research comments https://www.tiktok.com/@mason.automate/video/7717060767236902158 --top=6 --pretty",
    ],
  },
  {
    name: "research.video",
    description: "Extract playable/downloadable MP4 metadata and quality variants from a supported platform video URL (WeChat Channels, TikTok, Douyin, Xiaohongshu, Kuaishou, Instagram, X, or Bilibili progressive MP4)",
    auth: "full",
    risk: "read",
    dryRun: true,
    dryRunMode: "server",
    args: [
      {
        name: "url",
        type: "string",
        required: true,
        description: "Video post or share URL (wechat_channels, tiktok, douyin, xiaohongshu, kuaishou, instagram, x, or bilibili)",
      },
    ],
    flags: [
      { name: "quality", type: "string", description: "Target quality: highest (default) | default | <spec> (e.g. xWR111, 720p)" },
      { name: "output", type: "file", description: "Optional local MP4 destination path; parent directory must exist" },
      { name: "overwrite", type: "boolean", description: "Explicitly permit replacing an existing output file" },
    ],
    output: {
      fields: [
        "platform",
        "id",
        "url",
        "title",
        "description",
        "author_handle",
        "author_name",
        "published_at",
        "duration_sec",
        "likes",
        "comments",
        "shares",
        "collects",
        "cover_url",
        "selected_quality",
        "width",
        "height",
        "codec",
        "bitrate_kbps",
        "file_size_bytes",
        "stream_url",
        "download_url",
        "expires_at",
        "variants",
        "warnings",
        "cost_usd",
      ],
    },
    examples: [
      "omnimux research video https://weixin.qq.com/sph/example --quality=highest --pretty",
      "omnimux research video https://www.douyin.com/video/7717150431624957210 --output ./video.mp4",
      "omnimux research video https://www.bilibili.com/video/BV1xx411c7XD --dry-run --pretty",
    ],
  },
  {
    name: "discover",
    description: "Search built-in CLI commands and live gateway models with health status and pricing",
    auth: "base",
    risk: "read",
    dryRun: false,
    flags: [
      { name: "query", type: "string", required: false, description: "Keyword query to search commands and models" },
      { name: "family", type: "string", required: false, description: "Filter models by family (data | text | image | video | audio | other)" },
      { name: "tag", type: "string", required: false, description: "Filter models by gateway tag substring" },
      { name: "limit", type: "number", required: false, default: 15, description: "Max items per section (1-50)" },
      { name: "include-unavailable", type: "boolean", required: false, default: false, description: "Include degraded/outage models in results" },
      { name: "cli-only", type: "boolean", required: false, default: false, description: "Search only CLI schema leaves" },
      { name: "models-only", type: "boolean", required: false, default: false, description: "Search only gateway models" },
    ],
    examples: [
      "omnimux discover -q tiktok --pretty",
      "omnimux discover --family=data --limit=20 --pretty",
    ],
  },
  {
    name: "inspect",
    description: "Inspect live capability contract, pricing, and measured health for a gateway model",
    auth: "base",
    risk: "read",
    dryRun: false,
    positionals: [
      { name: "model", required: true, description: "Gateway model name" },
    ],
    flags: [
      { name: "model", type: "string", required: false, description: "Gateway model name (alternative to positional)" },
    ],
    examples: [
      "omnimux inspect jina-reader-v1 --pretty",
      "omnimux inspect wan-3.0 --pretty",
    ],
  },
  {
    name: "read",
    description: "Fetch and convert any public webpage URL to clean Markdown or JSON via /v1/reader",
    auth: "full",
    risk: "read",
    dryRun: true,
    positionals: [
      { name: "url", required: true, description: "Public HTTP/HTTPS webpage URL" },
    ],
    flags: [
      { name: "url", type: "string", required: false, description: "Target URL (alternative to positional)" },
      { name: "model", type: "string", required: false, default: "jina-reader-v1", description: "Reader model name" },
      { name: "format", type: "string", required: false, default: "markdown", description: "Output format: markdown | json" },
      { name: "retain-images", type: "string", required: false, description: "Image retention mode" },
      { name: "target-selector", type: "string", required: false, description: "CSS selector to include" },
      { name: "remove-selector", type: "string", required: false, description: "CSS selector to exclude" },
      { name: "wait-for-selector", type: "string", required: false, description: "CSS selector to wait for before extraction" },
      { name: "timeout", type: "string", required: false, description: "Reader upstream timeout in seconds" },
      { name: "with-links-summary", type: "boolean", required: false, default: false, description: "Include links summary section" },
      { name: "with-images-summary", type: "boolean", required: false, default: false, description: "Include images summary section" },
      { name: "with-generated-alt", type: "boolean", required: false, default: false, description: "Request generated image alt text" },
      { name: "no-cache", type: "boolean", required: false, default: false, description: "Bypass upstream reader cache" },
      { name: "respond-with", type: "string", required: false, description: "Override reader respond_with directive" },
      { name: "token-id", type: "number", required: false, description: "Explicit API token id (auto-selected if omitted)" },
      { name: "output", type: "string", required: false, description: "Write extracted content to file" },
      { name: "dry-run", type: "boolean", required: false, default: false, description: "Validate request without upstream HTTP call or charge" },
    ],
    examples: [
      "omnimux read https://example.com --dry-run --pretty",
      "omnimux read https://example.com --format=markdown --pretty",
    ],
  },
  {
    name: "run",
    description: "Invoke any OmniMux /v1/* model endpoint with in-memory API key resolution and optional --wait polling",
    auth: "full",
    risk: "write",
    dryRun: true,
    positionals: [
      { name: "model", required: true, description: "Target gateway model name" },
    ],
    flags: [
      { name: "model", type: "string", required: false, description: "Target gateway model name" },
      { name: "input", type: "string", required: false, description: "JSON input object" },
      { name: "input-file", type: "string", required: false, description: "Path to JSON input file" },
      { name: "prompt", type: "string", required: false, description: "Plain-text prompt shorthand" },
      { name: "endpoint", type: "string", required: false, description: "Explicit /v1/* or /suno/* path override" },
      { name: "token-id", type: "number", required: false, description: "Explicit API token id (auto-selected if omitted)" },
      { name: "wait", type: "number", required: false, description: "Poll async task_id until completion (optional max seconds, default 120)" },
      { name: "output", type: "string", required: false, description: "Write response or binary output to file" },
      { name: "dry-run", type: "boolean", required: false, default: false, description: "Build request payload offline without calling gateway" },
    ],
    examples: [
      "omnimux run tiktok-shop-search -i '{\"query\":\"stand\"}' --dry-run --pretty",
      "omnimux run gpt-4o-mini --prompt 'Hello' --pretty",
    ],
  },
  {
    name: "files.quota",
    description: "Inspect gateway media file storage quota usage",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: [
      "omnimux files quota --pretty",
    ],
  },
  {
    name: "files.upload",
    description: "Upload a local file to gateway file storage",
    auth: "full",
    risk: "write",
    dryRun: true,
    positionals: [
      { name: "path", required: true, description: "Local file path" },
    ],
    flags: [
      { name: "path", type: "string", required: false, default: "photos", description: "Target storage directory (default: photos)" },
      { name: "dry-run", type: "boolean", required: false, default: false, description: "Validate local file without uploading" },
    ],
    examples: [
      "omnimux files upload ./sample.png --dry-run --pretty",
    ],
  },
  {
    name: "files.upload-url",
    description: "Ingest a remote HTTP/HTTPS URL into gateway file storage",
    auth: "full",
    risk: "write",
    dryRun: true,
    positionals: [
      { name: "url", required: true, description: "Remote HTTP/HTTPS media URL" },
    ],
    flags: [
      { name: "path", type: "string", required: false, default: "photos", description: "Target storage directory" },
      { name: "file-name", type: "string", required: false, description: "Optional stored file name" },
      { name: "dry-run", type: "boolean", required: false, default: false, description: "Validate URL without uploading" },
    ],
    examples: [
      "omnimux files upload-url https://example.com/a.png --dry-run --pretty",
    ],
  },
  {
    name: "runs.list",
    description: "List async video/media tasks created by the signed-in user",
    auth: "full",
    risk: "read",
    dryRun: false,
    flags: [
      { name: "platform", type: "string", required: false, description: "Filter by upstream platform" },
      { name: "status", type: "string", required: false, description: "Filter by task status" },
      { name: "action", type: "string", required: false, description: "Filter by task action" },
      { name: "page", type: "number", required: false, default: 1, description: "Page number" },
      { name: "page-size", type: "number", required: false, default: 20, description: "Items per page (1-100)" },
    ],
    examples: [
      "omnimux runs list --pretty",
    ],
  },
  {
    name: "runs.get",
    description: "Fetch or wait on an async task via /v1/tasks/:task_id",
    auth: "full",
    risk: "read",
    dryRun: false,
    positionals: [
      { name: "task_id", required: true, description: "Gateway task key/id" },
    ],
    flags: [
      { name: "task-id", type: "string", required: false, description: "Task id (alternative to positional)" },
      { name: "token-id", type: "number", required: false, description: "Explicit API token id" },
      { name: "wait", type: "number", required: false, description: "Poll until terminal state (max seconds, default 120)" },
      { name: "output", type: "string", required: false, description: "Write task status JSON to file" },
    ],
    examples: [
      "omnimux runs get task_123 --pretty",
    ],
  },
  {
    name: "runs.artifacts",
    description: "Fetch normalized output artifacts for a task via /v1/tasks/:task_id/artifacts",
    auth: "full",
    risk: "read",
    dryRun: false,
    positionals: [
      { name: "task_id", required: true, description: "Gateway task key/id" },
    ],
    flags: [
      { name: "task-id", type: "string", required: false, description: "Task id (alternative to positional)" },
      { name: "token-id", type: "number", required: false, description: "Explicit API token id" },
    ],
    examples: [
      "omnimux runs artifacts task_123 --pretty",
    ],
  },
  {
    name: "runs.usage",
    description: "Inspect recent request logs and aggregated usage statistics",
    auth: "full",
    risk: "read",
    dryRun: false,
    flags: [
      { name: "model", type: "string", required: false, description: "Filter by model name" },
      { name: "page", type: "number", required: false, default: 1, description: "Page number" },
      { name: "page-size", type: "number", required: false, default: 20, description: "Items per page (1-100)" },
    ],
    examples: [
      "omnimux runs usage --pretty",
    ],
  },
  {
    name: "whoami",
    description: "Show signed-in user profile, groups, quota USD summary, and default_token_id",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: [
      "omnimux whoami --pretty",
    ],
  },
  {
    name: "wallet.info",
    description: "Show available top-up methods, exchange rates, and quick top-up presets",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: [
      "omnimux wallet info --pretty",
    ],
  },
  {
    name: "wallet.history",
    description: "List wallet top-up orders",
    auth: "full",
    risk: "read",
    dryRun: false,
    flags: [
      { name: "page", type: "number", required: false, default: 1, description: "Page number" },
      { name: "page-size", type: "number", required: false, default: 20, description: "Items per page" },
      { name: "keyword", type: "string", required: false, description: "Filter orders by trade/order keyword" },
    ],
    examples: [
      "omnimux wallet history --pretty",
    ],
  },
  {
    name: "wallet.subscriptions",
    description: "View active account subscriptions and remaining entitlements",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: [
      "omnimux wallet subscriptions --pretty",
    ],
  },
  {
    name: "wallet.plans",
    description: "List purchasable subscription plans",
    auth: "full",
    risk: "read",
    dryRun: false,
    examples: [
      "omnimux wallet plans --pretty",
    ],
  },
  {
    name: "wallet.redeem",
    description: "Redeem a top-up voucher code",
    auth: "full",
    risk: "write",
    dryRun: true,
    positionals: [
      { name: "key", required: true, description: "Redemption code" },
    ],
    flags: [
      { name: "dry-run", type: "boolean", required: false, default: false, description: "Validate code format without submitting" },
    ],
    examples: [
      "omnimux wallet redeem YOUR_CODE --dry-run --pretty",
    ],
  },
  {
    name: "wallet.topup",
    description: "Generate a hosted checkout URL for wallet top-up (completed in browser)",
    auth: "full",
    risk: "write",
    dryRun: true,
    flags: [
      { name: "amount", type: "number", required: false, description: "Top-up amount (1-10000)" },
      { name: "method", type: "string", required: false, description: "Payment method: stripe | waffo_pancake | waffo | creem" },
      { name: "product-id", type: "string", required: false, description: "Product id (required for creem)" },
      { name: "no-open", type: "boolean", required: false, default: false, description: "Return checkout_url without launching browser" },
      { name: "dry-run", type: "boolean", required: false, default: false, description: "Preview top-up payload without creating checkout session" },
    ],
    examples: [
      "omnimux wallet topup --amount=10 --no-open --dry-run --pretty",
    ],
  },
);

/**
 * Top-level command → auth level for bin.js (coarse).
 * Nested leaves may require finer resolution later.
 */
function topLevelAuth(name) {
  const leaf = LEAVES.find((l) => l.name === name);
  if (leaf) return leaf.auth;
  // Nested only: use parent prefix
  const parent = LEAVES.find((l) => l.name.startsWith(name + "."));
  return parent ? parent.auth : "none";
}

/**
 * @param {string} [name]
 * @returns {LeafMeta|LeafMeta[]|null}
 */
function getLeaf(name) {
  if (!name) return null;
  return LEAVES.find((l) => l.name === name) || null;
}

/**
 * @returns {LeafMeta[]}
 */
function listLeaves() {
  return LEAVES.slice();
}

function formatLeafSchema(l) {
  const entry = {
    name: l.name,
    description: l.description,
    auth: l.auth,
    risk: l.risk,
    dry_run: Boolean(l.dryRun),
  };
  if (l.dryRunMode) entry.dry_run_mode = l.dryRunMode;
  if (l.args) entry.args = l.args;
  entry.flags = l.flags || [];
  if (l.output) entry.output = l.output;
  entry.examples = l.examples || [];
  return entry;
}

/**
 * Schema payload for agents.
 * @param {string} [name]
 */
function schemaPayload(name) {
  if (!name) {
    return {
      contract_version: require("./errors").CONTRACT_VERSION,
      commands: LEAVES.map(formatLeafSchema),
    };
  }
  const leaf = getLeaf(name);
  if (!leaf) return null;
  return {
    contract_version: require("./errors").CONTRACT_VERSION,
    command: formatLeafSchema(leaf),
  };
}

module.exports = {
  LEAVES,
  listLeaves,
  getLeaf,
  topLevelAuth,
  schemaPayload,
};
