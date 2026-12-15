/**
 * Adapter from CLI leaf metadata (registry.js) to MCP Tool definitions and strict argv arrays.
 *
 * Surfaces:
 * - "curated" (default): 18 high-cohesion domain tools across 8 default toolsets
 *   (account, media, assets, influencer, inspiration, social, research, relay) plus 2 opt-in
 *   `hosted` tools via `--toolsets ...`, keeping context lean for hosts with 40/80 tool caps.
 * - "full": 1:1 projection of every exposed CLI leaf (for scripts/power users via `--surface full`).
 *
 * Security boundary:
 * - Never exposes token reveal/injection leaves, interactive auth mutators, config mutators,
 *   self-update mutators, or recursive mcp/setup leaves.
 * - Keeps read/write annotations separated and preserves confirm_yes (--yes) and dry_run (--dry-run).
 */

const { listLeaves } = require("./registry");
const { UsageError } = require("./errors");

const SUPPORTED_MCP_SURFACES = ["curated", "full"];
const DEFAULT_MCP_SURFACE = "curated";

const DEFAULT_STDIO_MCP_TOOLSETS = [
  "account",
  "media",
  "assets",
  "influencer",
  "inspiration",
  "social",
  "research",
  "relay",
];

const STDIO_MCP_TOOLSETS = [...DEFAULT_STDIO_MCP_TOOLSETS, "hosted"];

const MCP_EXCLUDED_LEAVES = new Set([
  "tokens.copy",
  "tokens.apply",
  "tokens.exec",
  "login",
  "logout",
  "config",
  "scan-config",
  "update",
  "doctor",
  "skill",
  "skill.status",
  "skill.install",
  "skill.update",
  "skill.uninstall",
  "mcp.serve",
  "mcp.tools",
  "mcp.remote",
  "setup",
  "setup.check",
  "inspiration",
  "help",
  "schema",
  "social",
  "hosted",
]);

const TRI_STATE_BOOLEANS = new Set([
  "identity-lock",
  "is-aigc",
  "allow-comment",
  "allow-duet",
  "allow-stitch",
  "commercial-content",
  "your-brand",
  "branded-content",
  "music-usage-confirmed",
  "refresh",
]);

const MCP_FLAG_PROP_OVERRIDES = {
  "files.upload:path": "upload_path",
};

const VALID_MCP_NAME = /^[a-zA-Z0-9_-]{1,64}$/;

/**
 * Curated high-cohesion domain specs (18 default across 8 toolsets + 2 opt-in hosted).
 * Read and write actions stay strictly separated so hosts only gate mutating/billable calls.
 */
const CURATED_MCP_SPECS = [
  {
    toolName: "omnimux_account_info",
    toolset: "account",
    readOnly: true,
    defaultAction: "whoami",
    description:
      "Read OmniMux account profile, USD balance/quota, wallet summary, user groups, login status, subscriptions, or plans.",
    actions: {
      whoami: { leaf: "whoami", note: "Current user profile, groups, quota, and default_token_id" },
      balance: { leaf: "balance", note: "Live balance and quota fields" },
      wallet_info: { leaf: "wallet.info", note: "Wallet top-up status and payment methods" },
      groups: { leaf: "groups", note: "Available user billing groups" },
      login_status: { leaf: "login.status", note: "Local PAT session status (pass verify=true for server check)" },
      subscriptions: { leaf: "wallet.subscriptions", note: "Active subscriptions" },
      plans: { leaf: "wallet.plans", note: "Available subscription plans" },
    },
  },
  {
    toolName: "omnimux_usage_logs",
    toolset: "account",
    readOnly: true,
    description:
      "Inspect account credit top-up history, recent gateway run usage logs, or filtered task runs list.",
    actions: {
      wallet_history: { leaf: "wallet.history", note: "Order and credit history" },
      runs_usage: { leaf: "runs.usage", note: "Recent usage/consume logs" },
      runs_list: {
        leaf: "runs.list",
        note: "List gateway async/task runs (filter action via task_action)",
        propAliases: { action: "task_action" },
      },
    },
  },
  {
    toolName: "omnimux_models_list",
    toolset: "media",
    readOnly: true,
    defaultAction: "models",
    description:
      "Discover enabled models, search 68 TTS voices, fetch model pricing, browse capabilities, or inspect one model contract.",
    actions: {
      models: { leaf: "models", note: "Models permitted for your account" },
      voices: { leaf: "voices", note: "Search built-in Doubao TTS 3.0 voices" },
      pricing: { leaf: "pricing", note: "Model pricing and group multipliers" },
      discover: { leaf: "discover", note: "Filter models and CLI capabilities by query, family, or tag" },
      inspect: { leaf: "inspect", note: "Inspect full capability contract and parameter bounds for a model" },
    },
  },
  {
    toolName: "omnimux_file_upload",
    toolset: "media",
    readOnly: false,
    description:
      "Check file storage quota, stream-upload a local file, or fetch a remote URL into gateway file storage (supports dry_run).",
    actions: {
      quota: { leaf: "files.quota", note: "Check storage quota usage" },
      upload: {
        leaf: "files.upload",
        note: "Stream-upload local file at path to optional upload_path directory",
      },
      upload_url: {
        leaf: "files.upload-url",
        note: "Upload a public media url to optional upload_path directory",
        propAliases: { path: "upload_path" },
      },
    },
  },
  {
    toolName: "omnimux_task_get",
    toolset: "media",
    readOnly: true,
    description:
      "Poll async task status, wait for completion, download outputs, inspect run artifacts, or look up influencer/recreate requests.",
    actions: {
      run_get: { leaf: "runs.get", note: "Poll a /v1 or /suno async task" },
      run_artifacts: { leaf: "runs.artifacts", note: "List downloadable run artifacts" },
      influencer_task_list: { leaf: "influencer.task.list", note: "List recent AI Influencer tasks" },
      influencer_task_get: { leaf: "influencer.task.get", note: "Get status and outputs of an AI Influencer task" },
      influencer_task_wait: { leaf: "influencer.task.wait", note: "Wait until an AI Influencer task reaches a terminal state" },
      influencer_task_download: { leaf: "influencer.task.download", note: "Download finished AI Influencer task output to disk" },
      influencer_request_get: { leaf: "influencer.request.get", note: "Resolve idempotent --request-id task state" },
      recreate_get: { leaf: "influencer.recreate.get", note: "Get recreate analysis result" },
      recreate_wait: { leaf: "influencer.recreate.wait", note: "Wait for recreate analysis result" },
    },
  },
  {
    toolName: "omnimux_web_read",
    toolset: "media",
    readOnly: true,
    leaf: "read",
  },
  {
    toolName: "omnimux_assets_catalog",
    toolset: "assets",
    readOnly: true,
    leaf: "assets.catalog",
  },
  {
    toolName: "omnimux_assets_list",
    toolset: "assets",
    readOnly: true,
    leaf: "assets.list",
  },
  {
    toolName: "omnimux_assets_resolve",
    toolset: "assets",
    readOnly: true,
    leaf: "assets.resolve",
  },
  {
    toolName: "omnimux_influencer_assets",
    toolset: "influencer",
    readOnly: true,
    description:
      "Inspect AI Influencer taxonomy, studio options, presets, explore feed, templates, visual styles, characters, or video motion.",
    actions: {
      taxonomy: { leaf: "influencer.taxonomy", note: "Character/video taxonomy options" },
      options: { leaf: "influencer.options", note: "Supported models, ratios, and constraints" },
      presets_list: { leaf: "influencer.presets.list", note: "List styling presets" },
      presets_get: { leaf: "influencer.presets.get", note: "Get one preset detail" },
      explore_list: { leaf: "influencer.explore.list", note: "Browse explore video catalog" },
      explore_get: { leaf: "influencer.explore.get", note: "Get one explore item" },
      templates_list: { leaf: "influencer.templates.list", note: "List reference styling templates" },
      templates_get: { leaf: "influencer.templates.get", note: "Get one reference template" },
      styles_list: { leaf: "influencer.styles.list", note: "List visual styles" },
      styles_get: { leaf: "influencer.styles.get", note: "Get one visual style" },
      character_list: { leaf: "influencer.character.list", note: "List saved characters" },
      character_get: { leaf: "influencer.character.get", note: "Get one character task" },
      video_inspect: { leaf: "influencer.video.inspect", note: "Inspect motion/portrait eligibility of a video" },
    },
  },
  {
    toolName: "omnimux_influencer_create",
    toolset: "influencer",
    readOnly: false,
    description:
      "Start a billable AI Influencer character, multiview sheet, outfit styling, HD upscale, or video generation task.",
    actions: {
      character_create: { leaf: "influencer.character.create", note: "Generate a digital character portrait" },
      character_multiview: { leaf: "influencer.character.multiview", note: "Generate multi-view reference sheet from parent_task_id" },
      styling_create: { leaf: "influencer.styling.create", note: "Create 8-slot styling image composition" },
      upscale_create: { leaf: "influencer.upscale.create", note: "Run 4K image or HD video upscale" },
      video_create: { leaf: "influencer.video.create", note: "Generate an AI Influencer character video" },
    },
  },
  {
    toolName: "omnimux_influencer_analyze",
    toolset: "influencer",
    readOnly: false,
    leaf: "influencer.recreate.analyze",
  },
  {
    toolName: "omnimux_inspiration_browse",
    toolset: "inspiration",
    readOnly: true,
    defaultAction: "public",
    description:
      "Browse public or cloud inspiration templates, categories, tags, status, or individual items.",
    actions: {
      public: { leaf: "inspiration.public", note: "Browse public inspiration showcase" },
      list: { leaf: "inspiration.list", note: "Search cloud inspiration library" },
      get: { leaf: "inspiration.get", note: "Fetch a public share by share_id" },
      item: { leaf: "inspiration.item", note: "Fetch a cloud item by id" },
      categories: { leaf: "inspiration.categories", note: "List inspiration categories" },
      tags: { leaf: "inspiration.tags", note: "List inspiration tags" },
      status: { leaf: "inspiration.status", note: "Check inspiration service availability" },
    },
  },
  {
    toolName: "omnimux_inspiration_publish",
    toolset: "inspiration",
    readOnly: false,
    description:
      "Publish local media/prompts or share a cloud inspiration item as an expiring share link.",
    actions: {
      publish: { leaf: "inspiration.publish", note: "Publish local content to a share link" },
      share: { leaf: "inspiration.share", note: "Share an existing cloud inspiration item" },
    },
  },
  {
    toolName: "omnimux_social_accounts",
    toolset: "social",
    readOnly: true,
    defaultAction: "status",
    description:
      "Inspect social publishing readiness, TikTok seat quotas, connected accounts, creator info, or post delivery status.",
    actions: {
      status: { leaf: "social.status", note: "Check social publishing availability" },
      seats: { leaf: "social.seats", note: "Inspect purchased/vacant TikTok Direct seats" },
      accounts: { leaf: "social.accounts", note: "List connected accounts for provider (e.g. tiktok_direct)" },
      creator_info: { leaf: "social.creator-info", note: "Fetch official creator_info capabilities and privacy options" },
      post_status: { leaf: "social.post-status", note: "Poll status of a social post_id" },
    },
  },
  {
    toolName: "omnimux_social_post",
    toolset: "social",
    readOnly: false,
    defaultAction: "post",
    description:
      "Deliver official TikTok Direct video/photo drafts, upload social media assets, or generate/disconnect social OAuth links.",
    actions: {
      post: { leaf: "social.post", note: "Send a video or photo-carousel draft via tiktok_direct" },
      media_upload: {
        leaf: "social.media.upload",
        note: "Upload local upload_file for social posting",
        propAliases: { file: "upload_file" },
      },
      connect: { leaf: "social.connect", note: "Create account authorization URL" },
      disconnect: { leaf: "social.disconnect", note: "Disconnect a connected social account_id" },
    },
  },
  {
    toolName: "omnimux_research",
    toolset: "research",
    readOnly: true,
    description:
      "Query cross-platform creator research: search viral videos, extract opening transcripts, inspect channels, read comments, or extract MP4.",
    actions: {
      search: { leaf: "research.search", note: "Search viral posts across 7 platforms" },
      transcript: { leaf: "research.transcript", note: "Extract opening hook transcript from a post url" },
      channel: { leaf: "research.channel", note: "Fetch normalized creator channel profile and feed" },
      comments: { leaf: "research.comments", note: "Extract top comments from a post url" },
      video: { leaf: "research.video", note: "Resolve or download playable MP4 across 8 platforms" },
    },
  },
  {
    toolName: "omnimux_relay_execute",
    toolset: "relay",
    readOnly: false,
    leaf: "run",
  },
  {
    toolName: "omnimux_hosted_read",
    toolset: "hosted",
    readOnly: true,
    defaultAction: "status",
    description:
      "Read hosted social channel status, SKUs, channel details, scheduled tasks, or order state (enabled via --toolsets hosted).",
    actions: {
      status: { leaf: "hosted.status", note: "Check hosted channel service status" },
      skus: { leaf: "hosted.skus", note: "List hosted channel SKUs and pricing" },
      channels: { leaf: "hosted.channels", note: "List hosted channels" },
      channel: { leaf: "hosted.channel", note: "Inspect one hosted channel_id" },
      tasks: { leaf: "hosted.tasks", note: "List tasks for one hosted channel" },
      task: { leaf: "hosted.task", note: "Inspect one hosted task_id" },
      order: { leaf: "hosted.order", note: "Poll a hosted checkout order_id" },
    },
  },
  {
    toolName: "omnimux_hosted_write",
    toolset: "hosted",
    readOnly: false,
    description:
      "Update hosted brand info, queue posts, batch-post, cancel tasks, upload media, or initiate hosted channel purchases (enabled via --toolsets hosted).",
    actions: {
      brand: { leaf: "hosted.brand", note: "Update hosted channel brand profile" },
      post: { leaf: "hosted.post", note: "Publish or schedule a post on a hosted channel" },
      batch: { leaf: "hosted.batch", note: "Batch publish across hosted channels" },
      cancel: { leaf: "hosted.cancel", note: "Cancel a pending hosted task_id" },
      upload: { leaf: "hosted.upload", note: "Upload local media file for hosted posting" },
      buy: { leaf: "hosted.buy", note: "Create hosted channel purchase order (confirm_yes required)" },
      addon: { leaf: "hosted.addon", note: "Purchase hosted channel addon seats" },
      renew: { leaf: "hosted.renew", note: "Renew a hosted SKU (confirm_yes required)" },
    },
  },
];

function leafNameToMcpToolName(leafName) {
  return `omnimux_${String(leafName || "").replace(/[.-]/g, "_")}`;
}

function normalizePropName(rawName) {
  return String(rawName || "").replace(/^--/, "").replace(/-/g, "_");
}

function normalizeFlagToken(rawName) {
  return String(rawName || "").replace(/^--/, "");
}

function normalizeMcpSurface(raw) {
  if (raw === undefined || raw === null || raw === false) return DEFAULT_MCP_SURFACE;
  const val = String(raw).trim().toLowerCase();
  if (!val || !SUPPORTED_MCP_SURFACES.includes(val)) {
    throw new UsageError(
      `unknown MCP surface "${raw}"; expected one of: ${SUPPORTED_MCP_SURFACES.join(", ")}`,
      { param: "--surface" }
    );
  }
  return val;
}

function normalizeStdioToolsets(raw) {
  if (raw === undefined || raw === null || raw === false) return [];
  if (Array.isArray(raw) && raw.length === 0) return [];
  if (typeof raw === "string" && raw.trim() === "") {
    throw new UsageError(
      `--toolsets cannot be empty (valid: ${STDIO_MCP_TOOLSETS.join(", ")})`,
      { param: "--toolsets" }
    );
  }
  const items = Array.isArray(raw)
    ? raw.flatMap((v) => String(v).split(","))
    : String(raw).split(",");
  const seen = new Set();
  const out = [];
  for (const part of items) {
    const t = part.trim().toLowerCase();
    if (!t) continue;
    if (!STDIO_MCP_TOOLSETS.includes(t)) {
      throw new UsageError(
        `unknown stdio MCP toolset: ${t} (valid: ${STDIO_MCP_TOOLSETS.join(", ")})`,
        { param: "--toolsets" }
      );
    }
    if (!seen.has(t)) {
      seen.add(t);
      out.push(t);
    }
  }
  if (out.length === 0) {
    throw new UsageError(
      `--toolsets cannot be empty (valid: ${STDIO_MCP_TOOLSETS.join(", ")})`,
      { param: "--toolsets" }
    );
  }
  return out;
}

function leafToolset(leafName) {
  const name = String(leafName || "");
  if (name === "whoami" || name === "balance" || name === "groups" || name === "login.status") return "account";
  if (name.startsWith("wallet.")) return "account";
  if (name === "runs.list" || name === "runs.usage") return "account";
  if (name === "runs.get" || name === "runs.artifacts") return "media";
  if (name === "models" || name === "voices" || name === "pricing" || name === "discover" || name === "inspect" || name === "read" || name.startsWith("files.")) return "media";
  if (name === "run") return "relay";
  if (name.startsWith("assets.")) return "assets";
  if (name.startsWith("influencer.")) return "influencer";
  if (name.startsWith("inspiration.")) return "inspiration";
  if (name.startsWith("social.")) return "social";
  if (name.startsWith("research.")) return "research";
  if (name.startsWith("hosted.")) return "hosted";
  if (name === "tokens" || name.startsWith("tokens.")) return "account";
  return "other";
}

function flagSchemaProperty(flag) {
  const rawType = String(flag.type || "string").toLowerCase();
  const description = flag.description || "";
  if (rawType.endsWith("[]")) {
    return {
      type: "array",
      items: { type: "string" },
      ...(description ? { description } : {}),
    };
  }
  if (rawType === "boolean") {
    return { type: "boolean", ...(description ? { description } : {}) };
  }
  if (rawType === "integer") {
    return { type: "integer", ...(description ? { description } : {}) };
  }
  if (rawType === "number") {
    return { type: "number", ...(description ? { description } : {}) };
  }
  if (rawType === "json" || rawType === "object") {
    return {
      type: "object",
      additionalProperties: true,
      ...(description ? { description: `${description} (JSON object)` } : {}),
    };
  }
  return { type: "string", ...(description ? { description } : {}) };
}

function compileLeafDescriptors(leaf) {
  const properties = {};
  const required = [];
  const bindings = [];

  const posList = leaf.args || leaf.positionals || [];
  for (const pos of posList) {
    const propName = normalizePropName(pos.name);
    properties[propName] = {
      type: pos.type === "integer" || pos.type === "number" ? pos.type : "string",
      ...(pos.description ? { description: pos.description } : {}),
    };
    if (pos.required) required.push(propName);
    bindings.push({ kind: "positional", propName, spec: pos });
  }

  for (const flag of leaf.flags || []) {
    const flagToken = normalizeFlagToken(flag.name);
    if (leaf.dryRun && flagToken === "dry-run") continue;
    if (leaf.risk === "high-risk-write" && flagToken === "yes") continue;
    const propName =
      MCP_FLAG_PROP_OVERRIDES[`${leaf.name}:${flagToken}`] || normalizePropName(flagToken);
    if (Object.hasOwn(properties, propName)) continue;
    properties[propName] = flagSchemaProperty(flag);
    if (flag.required) required.push(propName);
    bindings.push({ kind: "flag", propName, flagToken, spec: flag });
  }

  if (leaf.dryRun && !Object.hasOwn(properties, "dry_run")) {
    properties.dry_run = {
      type: "boolean",
      description: "Preview payload and validation offline without executing side effects (--dry-run)",
    };
    bindings.push({ kind: "dry_run", propName: "dry_run" });
  }

  if (leaf.risk === "high-risk-write" && !Object.hasOwn(properties, "confirm_yes")) {
    properties.confirm_yes = {
      type: "boolean",
      description:
        "Explicitly confirm this high-risk or billable operation after user approval (maps to --yes). Omit or set false to require confirmation.",
    };
    bindings.push({ kind: "confirm_yes", propName: "confirm_yes" });
  }

  return {
    kind: "leaf",
    toolName: leafNameToMcpToolName(leaf.name),
    toolset: leafToolset(leaf.name),
    leaf,
    bindings,
    inputSchema: {
      type: "object",
      properties,
      ...(required.length ? { required } : {}),
      additionalProperties: false,
    },
  };
}

function getLeafMap() {
  const map = new Map();
  for (const leaf of listLeaves()) {
    map.set(leaf.name, leaf);
  }
  return map;
}

function schemaTypeSignature(propSchema) {
  if (!propSchema || typeof propSchema !== "object") return "unknown";
  if (propSchema.type === "array") {
    return `array<${propSchema.items ? propSchema.items.type || "any" : "any"}>`;
  }
  return String(propSchema.type || "any");
}

function formatActionListSummary(actions) {
  return Object.entries(actions)
    .map(([key, spec]) => (spec.note ? `${key} (${spec.note})` : key))
    .join("; ");
}

function compileCuratedDescriptor(spec, leafMap) {
  if (!VALID_MCP_NAME.test(spec.toolName)) {
    throw new Error(`invalid curated MCP tool name: ${spec.toolName}`);
  }

  if (spec.leaf) {
    const leaf = leafMap.get(spec.leaf);
    if (!leaf) {
      throw new Error(`curated MCP tool ${spec.toolName} references unknown CLI leaf: ${spec.leaf}`);
    }
    const base = compileLeafDescriptors(leaf);
    return {
      ...base,
      kind: "leaf",
      toolName: spec.toolName,
      toolset: spec.toolset,
    };
  }

  const actionKeys = Object.keys(spec.actions || {});
  if (actionKeys.length === 0) {
    throw new Error(`curated MCP tool ${spec.toolName} must define actions or leaf`);
  }

  const properties = {
    action: {
      type: "string",
      enum: actionKeys,
      description: `${
        spec.defaultAction ? `Optional action (defaults to "${spec.defaultAction}")` : "Required action"
      }: ${formatActionListSummary(spec.actions)}`,
    },
  };
  const propSources = new Map([["action", { leaf: spec.toolName, sig: "string" }]]);
  const actionEntries = {};

  let anyDryRun = false;
  let anyHighRisk = false;
  let anyOpenWorld = false;

  for (const [actionKey, actionSpec] of Object.entries(spec.actions)) {
    const leaf = leafMap.get(actionSpec.leaf);
    if (!leaf) {
      throw new Error(
        `curated MCP tool ${spec.toolName} action "${actionKey}" references unknown CLI leaf: ${actionSpec.leaf}`
      );
    }
    if (leaf.dryRun) anyDryRun = true;
    if (leaf.risk === "high-risk-write") anyHighRisk = true;
    if (leaf.auth !== "none") anyOpenWorld = true;

    const compiledLeaf = compileLeafDescriptors(leaf);
    const propAliases = actionSpec.propAliases || {};
    const reverseAliases = {};
    const leafPropSchemas = compiledLeaf.inputSchema.properties || {};

    for (const [origProp, propSchema] of Object.entries(leafPropSchemas)) {
      if (origProp === "dry_run" || origProp === "confirm_yes") continue;
      const exposedProp = propAliases[origProp] || origProp;
      if (exposedProp === "action") {
        throw new Error(
          `curated MCP tool ${spec.toolName} action "${actionKey}" collides with reserved "action" parameter (add propAliases for ${origProp})`
        );
      }
      if (propAliases[origProp]) {
        reverseAliases[exposedProp] = origProp;
      }

      const sig = schemaTypeSignature(propSchema);
      const prev = propSources.get(exposedProp);
      if (prev && prev.sig !== sig) {
        throw new Error(
          `curated MCP tool ${spec.toolName} property "${exposedProp}" type conflict (${prev.leaf}:${prev.sig} vs ${leaf.name}:${sig})`
        );
      }
      propSources.set(exposedProp, { leaf: leaf.name, sig });

      if (!Object.hasOwn(properties, exposedProp)) {
        properties[exposedProp] = { ...propSchema };
      } else if (propSchema.description && !properties[exposedProp].description) {
        properties[exposedProp] = {
          ...properties[exposedProp],
          description: propSchema.description,
        };
      }
    }

    const leafAllowedKeys = new Set(compiledLeaf.bindings.map((b) => b.propName));
    const exposedAllowedKeys = new Set();
    for (const origProp of leafAllowedKeys) {
      if (origProp === "dry_run" || origProp === "confirm_yes") {
        exposedAllowedKeys.add(origProp);
      } else {
        exposedAllowedKeys.add(propAliases[origProp] || origProp);
      }
    }

    actionEntries[actionKey] = {
      actionKey,
      compiledLeaf,
      propAliases,
      reverseAliases,
      exposedAllowedKeys,
    };
  }

  if (anyDryRun && !Object.hasOwn(properties, "dry_run")) {
    properties.dry_run = {
      type: "boolean",
      description: "Preview payload and validation offline without executing side effects (--dry-run)",
    };
  }
  if (anyHighRisk && !Object.hasOwn(properties, "confirm_yes")) {
    properties.confirm_yes = {
      type: "boolean",
      description:
        "Explicitly confirm a high-risk or billable action after user approval (maps to --yes). Omit or set false to require confirmation.",
    };
  }

  let description = spec.description;
  if (anyHighRisk) {
    description += " [High-risk actions require confirm_yes=true, or use dry_run=true to preview]";
  }

  return {
    kind: "curated",
    toolName: spec.toolName,
    toolset: spec.toolset,
    readOnlyHint: Boolean(spec.readOnly),
    destructiveHint: anyHighRisk,
    idempotentHint: Boolean(spec.readOnly),
    openWorldHint: anyOpenWorld,
    defaultAction: spec.defaultAction || null,
    description,
    actions: actionEntries,
    actionKeys,
    allowedKeys: new Set(Object.keys(properties)),
    inputSchema: {
      type: "object",
      properties,
      ...(spec.defaultAction ? {} : { required: ["action"] }),
      additionalProperties: false,
    },
  };
}

function getExposedDescriptors(options = {}) {
  const readOnly = Boolean(options.readOnly);
  const surface = normalizeMcpSurface(options.surface);
  const requestedToolsets = normalizeStdioToolsets(options.toolsets);

  if (surface === "full") {
    const entries = [];
    const seenNames = new Set();
    const allowedSet = requestedToolsets.length > 0 ? new Set(requestedToolsets) : null;

    for (const leaf of listLeaves()) {
      if (MCP_EXCLUDED_LEAVES.has(leaf.name)) continue;
      if (readOnly && leaf.risk !== "read") continue;
      const compiled = compileLeafDescriptors(leaf);
      if (allowedSet && !allowedSet.has(compiled.toolset)) continue;
      if (!VALID_MCP_NAME.test(compiled.toolName)) {
        throw new Error(`invalid MCP tool name generated: ${compiled.toolName}`);
      }
      if (seenNames.has(compiled.toolName)) {
        throw new Error(`duplicate MCP tool name generated: ${compiled.toolName}`);
      }
      seenNames.add(compiled.toolName);
      entries.push(compiled);
    }
    return entries;
  }

  const activeToolsets = new Set(
    requestedToolsets.length > 0 ? requestedToolsets : DEFAULT_STDIO_MCP_TOOLSETS
  );
  const leafMap = getLeafMap();
  const entries = [];
  const seenNames = new Set();

  for (const spec of CURATED_MCP_SPECS) {
    if (!activeToolsets.has(spec.toolset)) continue;
    const isRead = spec.leaf ? Boolean(leafMap.get(spec.leaf)?.risk === "read") : Boolean(spec.readOnly);
    if (readOnly && !isRead) continue;
    const compiled = compileCuratedDescriptor(spec, leafMap);
    if (seenNames.has(compiled.toolName)) {
      throw new Error(`duplicate curated MCP tool name: ${compiled.toolName}`);
    }
    seenNames.add(compiled.toolName);
    entries.push(compiled);
  }
  return entries;
}

function descriptorToMcpTool(compiled) {
  if (compiled.kind === "curated") {
    return {
      name: compiled.toolName,
      description: compiled.description,
      inputSchema: compiled.inputSchema,
      annotations: {
        title: compiled.toolName,
        readOnlyHint: compiled.readOnlyHint,
        destructiveHint: compiled.destructiveHint,
        idempotentHint: compiled.idempotentHint,
        openWorldHint: compiled.openWorldHint,
      },
    };
  }

  const { toolName, leaf, inputSchema } = compiled;
  let description = leaf.description || leaf.name;
  if (leaf.risk === "high-risk-write") {
    description += " [Requires explicit user confirmation via confirm_yes=true, or use dry_run=true to preview]";
  }
  return {
    name: toolName,
    description,
    inputSchema,
    annotations: {
      title: leaf.name,
      readOnlyHint: leaf.risk === "read",
      destructiveHint: leaf.risk === "high-risk-write",
      idempotentHint: leaf.risk === "read",
      openWorldHint: leaf.auth !== "none",
    },
  };
}

function listMcpTools(options = {}) {
  return getExposedDescriptors(options).map(descriptorToMcpTool);
}

function findMcpTool(toolName, options = {}) {
  const entries = getExposedDescriptors(options);
  return entries.find((entry) => entry.toolName === toolName) || null;
}

function serializeScalar(value, propName) {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  throw new UsageError(`parameter "${propName}" must be a scalar value`, {
    subtype: "invalid_argument",
    param: propName,
  });
}

function buildLeafArgv(compiled, rawParams = {}) {
  if (rawParams === null || rawParams === undefined) rawParams = {};
  if (typeof rawParams !== "object" || Array.isArray(rawParams)) {
    throw new UsageError("tool arguments must be a JSON object", {
      subtype: "invalid_argument",
    });
  }

  const allowedKeys = new Set(compiled.bindings.map((b) => b.propName));
  for (const key of Object.keys(rawParams)) {
    if (!allowedKeys.has(key)) {
      throw new UsageError(`unknown tool parameter: ${key}`, {
        subtype: "invalid_argument",
        param: key,
      });
    }
  }

  const argv = compiled.leaf.name.split(".");

  for (const binding of compiled.bindings) {
    if (binding.kind !== "positional") continue;
    const val = rawParams[binding.propName];
    if (val === undefined || val === null || val === "") {
      if (binding.spec.required) {
        throw new UsageError(`missing required parameter: ${binding.propName}`, {
          subtype: "missing_required",
          param: binding.propName,
        });
      }
      continue;
    }
    const text = serializeScalar(val, binding.propName);
    if (!text) {
      throw new UsageError(`parameter "${binding.propName}" cannot be empty`, {
        subtype: "invalid_argument",
        param: binding.propName,
      });
    }
    if (text.startsWith("-")) {
      throw new UsageError(`parameter "${binding.propName}" cannot start with "-"`, {
        subtype: "invalid_argument",
        param: binding.propName,
      });
    }
    argv.push(text);
  }

  for (const binding of compiled.bindings) {
    if (binding.kind !== "flag") continue;
    const val = rawParams[binding.propName];
    if (val === undefined || val === null) continue;
    const rawType = String(binding.spec.type || "string").toLowerCase();
    const token = binding.flagToken;

    if (rawType.endsWith("[]")) {
      const items = Array.isArray(val) ? val : [val];
      for (const item of items) {
        argv.push(`--${token}=${serializeScalar(item, binding.propName)}`);
      }
      continue;
    }

    if (rawType === "boolean") {
      if (typeof val !== "boolean") {
        throw new UsageError(`parameter "${binding.propName}" must be a boolean`, {
          subtype: "invalid_argument",
          param: binding.propName,
        });
      }
      if (val === true) {
        argv.push(`--${token}`);
      } else if (TRI_STATE_BOOLEANS.has(token)) {
        argv.push(`--${token}=false`);
      }
      continue;
    }

    if (rawType === "json" || rawType === "object") {
      const text = typeof val === "string" ? val : JSON.stringify(val);
      argv.push(`--${token}=${text}`);
      continue;
    }

    if (rawType === "integer" || rawType === "number") {
      if (typeof val !== "number" || !Number.isFinite(val)) {
        throw new UsageError(`parameter "${binding.propName}" must be a finite ${rawType}`, {
          subtype: "invalid_argument",
          param: binding.propName,
        });
      }
      if (rawType === "integer" && !Number.isInteger(val)) {
        throw new UsageError(`parameter "${binding.propName}" must be an integer`, {
          subtype: "invalid_argument",
          param: binding.propName,
        });
      }
      argv.push(`--${token}=${val}`);
      continue;
    }

    const str = serializeScalar(val, binding.propName);
    argv.push(`--${token}=${str}`);
  }

  if (rawParams.dry_run !== undefined) {
    if (typeof rawParams.dry_run !== "boolean") {
      throw new UsageError('parameter "dry_run" must be a boolean', {
        subtype: "invalid_argument",
        param: "dry_run",
      });
    }
    if (rawParams.dry_run) argv.push("--dry-run");
  }

  if (rawParams.confirm_yes !== undefined) {
    if (typeof rawParams.confirm_yes !== "boolean") {
      throw new UsageError('parameter "confirm_yes" must be a boolean', {
        subtype: "invalid_argument",
        param: "confirm_yes",
      });
    }
    if (rawParams.confirm_yes) argv.push("--yes");
  }

  return argv;
}

function resolveMcpCall(compiled, rawParams = {}) {
  if (rawParams === null || rawParams === undefined) rawParams = {};
  if (typeof rawParams !== "object" || Array.isArray(rawParams)) {
    throw new UsageError("tool arguments must be a JSON object", {
      subtype: "invalid_argument",
    });
  }

  if (compiled.kind !== "curated") {
    return {
      argv: buildLeafArgv(compiled, rawParams),
      leafName: compiled.leaf.name,
    };
  }

  for (const key of Object.keys(rawParams)) {
    if (!compiled.allowedKeys.has(key)) {
      throw new UsageError(`unknown tool parameter: ${key}`, {
        subtype: "invalid_argument",
        param: key,
      });
    }
  }

  let actionKey;
  if (rawParams.action === undefined || rawParams.action === null || rawParams.action === "") {
    if (!compiled.defaultAction) {
      throw new UsageError("missing required parameter: action", {
        subtype: "missing_required",
        param: "action",
      });
    }
    actionKey = compiled.defaultAction;
  } else if (typeof rawParams.action !== "string") {
    throw new UsageError('parameter "action" must be a string', {
      subtype: "invalid_argument",
      param: "action",
    });
  } else {
    actionKey = rawParams.action.trim();
  }

  const entry = compiled.actions[actionKey];
  if (!entry) {
    throw new UsageError(
      `unknown action "${actionKey}" for ${compiled.toolName} (valid: ${compiled.actionKeys.join(", ")})`,
      {
        subtype: "invalid_argument",
        param: "action",
      }
    );
  }

  const leafParams = {};
  for (const [key, val] of Object.entries(rawParams)) {
    if (key === "action") continue;
    if (key === "dry_run") {
      if (typeof val !== "boolean") {
        throw new UsageError('parameter "dry_run" must be a boolean', {
          subtype: "invalid_argument",
          param: "dry_run",
        });
      }
      if (!entry.compiledLeaf.leaf.dryRun) {
        if (val === true) {
          throw new UsageError(`parameter "dry_run" is not supported for action "${actionKey}"`, {
            subtype: "invalid_argument",
            param: "dry_run",
          });
        }
        continue;
      }
      leafParams.dry_run = val;
      continue;
    }
    if (key === "confirm_yes") {
      if (typeof val !== "boolean") {
        throw new UsageError('parameter "confirm_yes" must be a boolean', {
          subtype: "invalid_argument",
          param: "confirm_yes",
        });
      }
      if (entry.compiledLeaf.leaf.risk !== "high-risk-write") {
        continue;
      }
      leafParams.confirm_yes = val;
      continue;
    }
    if (val === undefined || val === null) continue;
    if (!entry.exposedAllowedKeys.has(key)) {
      throw new UsageError(`parameter "${key}" is not supported for action "${actionKey}"`, {
        subtype: "invalid_argument",
        param: key,
      });
    }
    const targetProp = entry.reverseAliases[key] || key;
    leafParams[targetProp] = val;
  }

  return {
    argv: buildLeafArgv(entry.compiledLeaf, leafParams),
    leafName: entry.compiledLeaf.leaf.name,
  };
}

function buildArgvFromMcpCall(compiled, rawParams = {}) {
  return resolveMcpCall(compiled, rawParams).argv;
}

module.exports = {
  SUPPORTED_MCP_SURFACES,
  DEFAULT_MCP_SURFACE,
  DEFAULT_STDIO_MCP_TOOLSETS,
  STDIO_MCP_TOOLSETS,
  MCP_EXCLUDED_LEAVES,
  CURATED_MCP_SPECS,
  leafNameToMcpToolName,
  normalizeMcpSurface,
  normalizeStdioToolsets,
  leafToolset,
  listMcpTools,
  findMcpTool,
  resolveMcpCall,
  buildArgvFromMcpCall,
};
