/**
 * Inspiration commands via OmniMux Inspiration API.
 *
 * Public routes (auth: "base"):
 * - GET  /api/inspiration/v1/status
 * - GET  /api/inspiration/v1/categories
 * - GET  /api/inspiration/v1/public/inspirations
 * - GET  /api/inspiration/v1/share/:id
 *
 * Owner-authenticated routes (auth: "full"):
 * - POST /api/inspiration/v1/query
 * - GET  /api/inspiration/v1/inspirations/:id
 * - GET  /api/inspiration/v1/tags
 * - POST /api/inspiration/v1/share (publish / share)
 */

const fs = require("fs");

const { printJson, UsageError } = require("../lib/output");
const { apiRequest, joinUrl } = require("../lib/http");
const { uploadGatewayFile } = require("../lib/upload");
const { requireBaseUrl } = require("../lib/config");

const PUBLIC_TYPES = new Set(["video", "image", "link"]);
const PUBLIC_TRAFFIC_TYPES = new Set(["ad", "organic"]);
const PUBLIC_SORTS = new Set(["hot", "new", "views"]);
const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseInspirationFlags(args) {
  const flags = {};
  const positional = [];
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--dry-run") {
      flags.dryRun = true;
    } else if (a === "--category") {
      flags.category = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--category=")) {
      flags.category = a.slice("--category=".length);
    } else if (a === "--title") {
      flags.title = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--title=")) {
      flags.title = a.slice("--title=".length);
    } else if (a === "--prompt") {
      flags.prompt = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--prompt=")) {
      flags.prompt = a.slice("--prompt=".length);
    } else if (a === "--model") {
      flags.model = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--model=")) {
      flags.model = a.slice("--model=".length);
    } else if (a === "--description" || a === "--desc") {
      flags.description = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--description=")) {
      flags.description = a.slice("--description=".length);
    } else if (a.startsWith("--desc=")) {
      flags.description = a.slice("--desc=".length);
    } else if (a === "--media-type") {
      flags.mediaType = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--media-type=")) {
      flags.mediaType = a.slice("--media-type=".length);
    } else if (a === "--media-url" || a === "--media") {
      flags.mediaUrl = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--media-url=")) {
      flags.mediaUrl = a.slice("--media-url=".length);
    } else if (a.startsWith("--media=")) {
      flags.mediaUrl = a.slice("--media=".length);
    } else if (a === "--cover-url" || a === "--cover") {
      flags.coverUrl = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--cover-url=")) {
      flags.coverUrl = a.slice("--cover-url=".length);
    } else if (a.startsWith("--cover=")) {
      flags.coverUrl = a.slice("--cover=".length);
    } else if (a === "--id" || a === "--inspiration-id") {
      flags.id = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--inspiration-id=")) {
      flags.id = a.slice("--inspiration-id=".length);
    } else if (a.startsWith("--id=")) {
      flags.id = a.slice("--id=".length);
    } else if (a === "--group") {
      flags.group = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--group=")) {
      flags.group = a.slice("--group=".length);
    } else if (a === "--expire") {
      flags.expire = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--expire=")) {
      flags.expire = a.slice("--expire=".length);
    } else if (a === "--query" || a === "-q") {
      flags.query = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--query=")) {
      flags.query = a.slice("--query=".length);
    } else if (a === "--tags") {
      flags.tags = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--tags=")) {
      flags.tags = a.slice("--tags=".length);
    } else if (a === "--page") {
      flags.page = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--page=")) {
      flags.page = a.slice("--page=".length);
    } else if (a === "--page-size") {
      flags.pageSize = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--page-size=")) {
      flags.pageSize = a.slice("--page-size=".length);
    } else if (a === "--country") {
      flags.country = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--country=")) {
      flags.country = a.slice("--country=".length);
    } else if (a === "--type") {
      flags.type = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--type=")) {
      flags.type = a.slice("--type=".length);
    } else if (a === "--traffic-type") {
      flags.trafficType = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--traffic-type=")) {
      flags.trafficType = a.slice("--traffic-type=".length);
    } else if (a === "--sort") {
      flags.sort = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--sort=")) {
      flags.sort = a.slice("--sort=".length);
    } else if (a === "--duration-min") {
      flags.durationMin = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--duration-min=")) {
      flags.durationMin = a.slice("--duration-min=".length);
    } else if (a === "--duration-max") {
      flags.durationMax = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--duration-max=")) {
      flags.durationMax = a.slice("--duration-max=".length);
    } else if (a === "--views-min") {
      flags.viewsMin = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--views-min=")) {
      flags.viewsMin = a.slice("--views-min=".length);
    } else if (a === "--views-max") {
      flags.viewsMax = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--views-max=")) {
      flags.viewsMax = a.slice("--views-max=".length);
    } else if (a === "--posted-after") {
      flags.postedAfter = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--posted-after=")) {
      flags.postedAfter = a.slice("--posted-after=".length);
    } else if (a === "--posted-before") {
      flags.postedBefore = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--posted-before=")) {
      flags.postedBefore = a.slice("--posted-before=".length);
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag: ${a}`);
    } else {
      positional.push(a);
    }
  }
  return { flags, positional };
}

function mergeGlobalFlags(parsed, globals = {}) {
  const merged = { ...parsed };
  if (merged.group === undefined && globals.group !== undefined) merged.group = globals.group;
  if (merged.category === undefined && globals.category !== undefined) merged.category = globals.category;
  if (merged.model === undefined && globals.model !== undefined) merged.model = globals.model;
  if (merged.query === undefined && globals.query !== undefined) merged.query = globals.query;
  if (merged.pageSize === undefined && globals.pageSize !== undefined) merged.pageSize = globals.pageSize;
  if (merged.pageSize === undefined && globals.limit !== undefined) merged.pageSize = globals.limit;
  if (!merged.dryRun && globals.dryRun) merged.dryRun = true;
  return merged;
}

function parseIntField(raw, flagName, { min = 0, max = 1e12 } = {}) {
  const s = String(raw).trim();
  if (!/^\d+$/.test(s)) throw new UsageError(`${flagName} must be an integer`, { param: flagName });
  const n = Number(s);
  if (!Number.isSafeInteger(n) || n < min || n > max) {
    throw new UsageError(`${flagName} must be between ${min} and ${max}`, { param: flagName });
  }
  return n;
}

function validateDateField(raw, flagName) {
  const s = String(raw).trim();
  if (!DATE_RE.test(s) || Number.isNaN(Date.parse(`${s}T00:00:00Z`))) {
    throw new UsageError(`${flagName} must use YYYY-MM-DD format`, { param: flagName });
  }
  return s;
}

function resolveMediaField(baseUrl, value) {
  if (typeof value !== "string" || !value) return value;
  if (value.startsWith("/")) return joinUrl(baseUrl, value);
  return value;
}

function resolveInspirationMedia(baseUrl, data) {
  if (!data || typeof data !== "object" || !baseUrl) return data;
  if (Array.isArray(data)) return data.map((item) => resolveInspirationMedia(baseUrl, item));
  const out = { ...data };
  for (const key of ["coverUrl", "cover_url", "source_media_url"]) {
    if (typeof out[key] === "string" && out[key].startsWith("/")) {
      out[key] = resolveMediaField(baseUrl, out[key]);
    }
  }
  for (const listKey of ["mediaUrls", "media_urls"]) {
    if (Array.isArray(out[listKey])) {
      out[listKey] = out[listKey].map((u) => resolveMediaField(baseUrl, u));
    }
  }
  if (Array.isArray(out.items)) {
    out.items = out.items.map((item) => resolveInspirationMedia(baseUrl, item));
  }
  return out;
}

function emitOutput(data, ctxOut, globalFlags) {
  if (ctxOut && typeof ctxOut.ok === "function") {
    ctxOut.ok(data);
    return;
  }
  printJson(data, globalFlags);
}

function resolvePublicAuth(auth, globalFlags) {
  if (auth && auth.baseUrl) return auth;
  const { value: baseUrl } = requireBaseUrl(globalFlags && globalFlags.baseUrl);
  return { baseUrl, accessToken: "", userId: "" };
}

async function run(ctxOrArgs, authArg, globalFlagsArg) {
  let args = [];
  let auth = authArg;
  let globalFlags = globalFlagsArg || {};
  let ctxOut = null;

  if (Array.isArray(ctxOrArgs)) {
    args = ctxOrArgs;
  } else if (ctxOrArgs && typeof ctxOrArgs === "object") {
    args = ctxOrArgs.args || [];
    auth = ctxOrArgs.auth || authArg;
    globalFlags = ctxOrArgs.flags || globalFlagsArg || {};
    ctxOut = ctxOrArgs.out || null;
  }

  const { flags: rawFlags, positional } = parseInspirationFlags(args);
  const flags = mergeGlobalFlags(rawFlags, globalFlags);
  const action = positional[0];

  if (!action || action === "help") {
    emitOutput({ usage: HELP_TEXT }, ctxOut, globalFlags);
    return;
  }

  if (action === "status") {
    const json = await apiRequest(resolvePublicAuth(auth, globalFlags), "GET", "/api/inspiration/v1/status");
    emitOutput(json.data || json, ctxOut, globalFlags);
    return;
  }

  if (action === "categories") {
    await handleCategories(flags, auth, globalFlags, ctxOut);
    return;
  }

  if (action === "public") {
    await handlePublic(flags, auth, globalFlags, ctxOut);
    return;
  }

  if (action === "get") {
    const shareId = (positional[1] || flags.id || "").trim();
    if (!shareId) {
      throw new UsageError("usage: omnimux inspiration get <share_id>");
    }
    await handleGet(shareId, auth, globalFlags, ctxOut);
    return;
  }

  if (action === "list") {
    await handleList(flags, auth, globalFlags, ctxOut);
    return;
  }

  if (action === "item") {
    const id = (positional[1] || flags.id || "").trim();
    if (!id) {
      throw new UsageError("usage: omnimux inspiration item <inspiration_id>");
    }
    await handleItem(id, auth, globalFlags, ctxOut);
    return;
  }

  if (action === "tags") {
    const json = await apiRequest(auth, "GET", "/api/inspiration/v1/tags");
    emitOutput(json.data || json, ctxOut, globalFlags);
    return;
  }

  if (action === "publish") {
    await handlePublish(flags, auth, globalFlags, ctxOut);
    return;
  }

  if (action === "share") {
    const inspirationId = (positional[1] || flags.id || "").trim();
    if (!inspirationId) {
      throw new UsageError(
        "usage: omnimux inspiration share <inspiration_id> [--expire 3days|forever]"
      );
    }
    await handleShare(inspirationId, flags, auth, globalFlags, ctxOut);
    return;
  }

  throw new UsageError(
    `unknown action: omnimux inspiration ${action}. Available: status, categories, public, get, list, item, tags, publish, share`
  );
}

async function handlePublic(flags, auth, globalFlags, ctxOut) {
  const effectiveAuth = resolvePublicAuth(auth, globalFlags);
  const qs = new URLSearchParams();
  if (flags.page !== undefined) qs.set("page", String(parseIntField(flags.page, "--page", { min: 1, max: 100000 })));
  if (flags.pageSize !== undefined) qs.set("page_size", String(parseIntField(flags.pageSize, "--page-size", { min: 1, max: 100 })));
  if (flags.country !== undefined) {
    const country = String(flags.country).trim().toUpperCase();
    if (!/^[A-Z]{2}$/.test(country)) {
      throw new UsageError("--country must be a 2-letter country code (e.g. US)", { param: "--country" });
    }
    qs.set("country", country);
  }
  if (flags.type !== undefined) {
    const t = String(flags.type).trim();
    if (!PUBLIC_TYPES.has(t)) throw new UsageError("--type must be video, image, or link", { param: "--type" });
    qs.set("type", t);
  }
  if (flags.trafficType !== undefined) {
    const tt = String(flags.trafficType).trim();
    if (!PUBLIC_TRAFFIC_TYPES.has(tt)) throw new UsageError("--traffic-type must be ad or organic", { param: "--traffic-type" });
    qs.set("traffic_type", tt);
  }
  if (flags.sort !== undefined) {
    const sort = String(flags.sort).trim();
    if (!PUBLIC_SORTS.has(sort)) throw new UsageError("--sort must be hot, new, or views", { param: "--sort" });
    qs.set("sort", sort);
  }
  for (const [field, flagName] of [
    ["durationMin", "--duration-min"],
    ["durationMax", "--duration-max"],
    ["viewsMin", "--views-min"],
    ["viewsMax", "--views-max"],
  ]) {
    if (flags[field] !== undefined) {
      const apiKey = flagName.slice(2).replaceAll("-", "_");
      qs.set(apiKey, String(parseIntField(flags[field], flagName, { min: 0 })));
    }
  }
  if (flags.postedAfter !== undefined) qs.set("posted_after", validateDateField(flags.postedAfter, "--posted-after"));
  if (flags.postedBefore !== undefined) qs.set("posted_before", validateDateField(flags.postedBefore, "--posted-before"));

  const suffix = qs.toString() ? `?${qs.toString()}` : "";
  const json = await apiRequest(effectiveAuth, "GET", `/api/inspiration/v1/public/inspirations${suffix}`);
  const payload = resolveInspirationMedia(effectiveAuth.baseUrl, json.data || json);
  emitOutput(payload, ctxOut, globalFlags);
}

async function handleList(flags, auth, globalFlags, ctxOut) {
  const body = {};
  if (flags.query !== undefined && String(flags.query).trim() !== "") body.q = String(flags.query).trim();
  if (flags.category !== undefined && String(flags.category).trim() !== "") body.category = String(flags.category).trim();
  if (flags.tags !== undefined && String(flags.tags).trim() !== "") {
    body.tags = String(flags.tags).split(",").map((s) => s.trim()).filter(Boolean);
  }
  if (flags.country !== undefined) {
    const country = String(flags.country).trim().toUpperCase();
    if (!/^[A-Z]{2}$/.test(country)) throw new UsageError("--country must be a 2-letter country code", { param: "--country" });
    body.country = country;
  }
  if (flags.type !== undefined) {
    const t = String(flags.type).trim();
    if (!PUBLIC_TYPES.has(t)) throw new UsageError("--type must be video, image, or link", { param: "--type" });
    body.type = t;
  }
  if (flags.trafficType !== undefined) {
    const tt = String(flags.trafficType).trim();
    if (!PUBLIC_TRAFFIC_TYPES.has(tt)) throw new UsageError("--traffic-type must be ad or organic", { param: "--traffic-type" });
    body.traffic_type = tt;
  }
  if (flags.sort !== undefined) body.sort = String(flags.sort).trim();
  if (flags.page !== undefined) body.page = parseIntField(flags.page, "--page", { min: 1, max: 100000 });
  if (flags.pageSize !== undefined) body.page_size = parseIntField(flags.pageSize, "--page-size", { min: 1, max: 100 });
  for (const [field, flagName] of [
    ["durationMin", "--duration-min"],
    ["durationMax", "--duration-max"],
    ["viewsMin", "--views-min"],
    ["viewsMax", "--views-max"],
  ]) {
    if (flags[field] !== undefined) {
      body[flagName.slice(2).replaceAll("-", "_")] = parseIntField(flags[field], flagName, { min: 0 });
    }
  }
  if (flags.postedAfter !== undefined) body.posted_after = validateDateField(flags.postedAfter, "--posted-after");
  if (flags.postedBefore !== undefined) body.posted_before = validateDateField(flags.postedBefore, "--posted-before");

  const json = await apiRequest(auth, "POST", "/api/inspiration/v1/query", body);
  const payload = resolveInspirationMedia(auth && auth.baseUrl, json.data || json);
  emitOutput(payload, ctxOut, globalFlags);
}

async function handleItem(id, auth, globalFlags, ctxOut) {
  const json = await apiRequest(auth, "GET", `/api/inspiration/v1/inspirations/${encodeURIComponent(id)}`);
  const payload = resolveInspirationMedia(auth && auth.baseUrl, json.data || json);
  emitOutput(payload, ctxOut, globalFlags);
}

async function handlePublish(flags, auth, globalFlags, ctxOut) {
  const category = (flags.category || "").trim();
  if (!category) {
    throw new UsageError(
      "必须包含灵感分类才能发布 (category is required, use --category <category>)"
    );
  }

  const title = (flags.title || "").trim();
  let prompt = (flags.prompt || "").trim();

  // If prompt is a valid file path, load from file
  if (prompt && fs.existsSync(prompt)) {
    try {
      prompt = fs.readFileSync(prompt, "utf-8").trim();
    } catch {
      // keep prompt as string if read fails
    }
  }

  if (!title || !prompt) {
    throw new UsageError(
      "必须包含灵感核心数据(标题与提示词)才能发布 (title and prompt are required, use --title <title> --prompt <prompt>)"
    );
  }

  const rawMedia = (flags.mediaUrl || "").trim();
  const rawCover = (flags.coverUrl || "").trim();

  let mediaType = (flags.mediaType || "").trim();
  if (!mediaType) {
    const candidate = rawMedia.toLowerCase();
    if (
      candidate.endsWith(".png") ||
      candidate.endsWith(".jpg") ||
      candidate.endsWith(".jpeg") ||
      candidate.endsWith(".webp") ||
      candidate.endsWith(".gif")
    ) {
      mediaType = "image";
    } else {
      mediaType = "video";
    }
  }

  const buildPayload = (mediaUrl, coverUrl) => {
    const payload = {
      source: "local",
      category,
      title,
      prompt,
      model: flags.model || "Universal",
      description: flags.description || "",
      media_type: mediaType,
      media_url: mediaUrl,
      cover_url: coverUrl,
    };
    if (flags.expire) payload.expire = flags.expire;
    return payload;
  };

  if (flags.dryRun) {
    const localUploads = [];
    if (rawMedia && fs.existsSync(rawMedia) && fs.statSync(rawMedia).isFile()) {
      localUploads.push({ role: "media", path: rawMedia, bucket: "inspiration-videos" });
    }
    if (rawCover && fs.existsSync(rawCover) && fs.statSync(rawCover).isFile()) {
      localUploads.push({ role: "cover", path: rawCover, bucket: "inspiration-covers" });
    }
    emitOutput(
      {
        dry_run: true,
        would: "POST /api/inspiration/v1/share",
        payload: buildPayload(rawMedia, rawCover),
        local_uploads: localUploads,
      },
      ctxOut,
      globalFlags
    );
    return;
  }

  let mediaUrl = rawMedia;
  let coverUrl = rawCover;

  // If mediaUrl points to a local file, upload it directly to R2 via gateway
  if (mediaUrl && fs.existsSync(mediaUrl)) {
    const stat = fs.statSync(mediaUrl);
    if (stat.isFile()) {
      const uploaded = await uploadGatewayFile(auth, mediaUrl, "inspiration-videos");
      if (uploaded && (uploaded.file_url || uploaded.download_url)) {
        mediaUrl = uploaded.file_url || uploaded.download_url;
      }
    }
  }

  // If coverUrl points to a local file, upload it directly to R2 via gateway
  if (coverUrl && fs.existsSync(coverUrl)) {
    const stat = fs.statSync(coverUrl);
    if (stat.isFile()) {
      const uploaded = await uploadGatewayFile(auth, coverUrl, "inspiration-covers");
      if (uploaded && (uploaded.file_url || uploaded.download_url)) {
        coverUrl = uploaded.file_url || uploaded.download_url;
      }
    }
  }

  const json = await apiRequest(
    auth,
    "POST",
    "/api/inspiration/v1/share",
    buildPayload(mediaUrl, coverUrl)
  );

  emitOutput(json.data || json, ctxOut, globalFlags);
}

async function handleShare(inspirationId, flags, auth, globalFlags, ctxOut) {
  const payload = {
    source: "cloud",
    inspiration_id: inspirationId,
  };
  if (flags.expire) {
    payload.expire = flags.expire;
  }

  if (flags.dryRun) {
    emitOutput(
      {
        dry_run: true,
        would: "POST /api/inspiration/v1/share",
        payload,
      },
      ctxOut,
      globalFlags
    );
    return;
  }

  const json = await apiRequest(
    auth,
    "POST",
    "/api/inspiration/v1/share",
    payload
  );

  emitOutput(json.data || json, ctxOut, globalFlags);
}

async function handleGet(shareId, auth, globalFlags, ctxOut) {
  const effectiveAuth = resolvePublicAuth(auth, globalFlags);
  const json = await apiRequest(
    effectiveAuth,
    "GET",
    `/api/inspiration/v1/share/${encodeURIComponent(shareId)}`
  );

  emitOutput(resolveInspirationMedia(effectiveAuth.baseUrl, json.data || json), ctxOut, globalFlags);
}

async function handleCategories(flags, auth, globalFlags, ctxOut) {
  const effectiveAuth = resolvePublicAuth(auth, globalFlags);
  const group = (flags.group || "").trim();
  const query = group ? `?group=${encodeURIComponent(group)}` : "";
  const json = await apiRequest(
    effectiveAuth,
    "GET",
    `/api/inspiration/v1/categories${query}`
  );

  emitOutput(json.data || json, ctxOut, globalFlags);
}

const HELP_TEXT = `Usage: omnimux inspiration <action> [options]

Public actions (no login required):
  status       Check inspiration service readiness
  categories   Get standard category dictionary [--group ecommerce|video|lifestyle|creative|general]
  public       Browse public inspiration library [--country US] [--type video|image|link] [--sort hot|new|views] [--page 1] [--page-size 30]
  get <id>     Read one shared inspiration payload by share ID

Authenticated actions:
  list         Query cloud inspirations [--query <kw>] [--category <c>] [--tags t1,t2] [--page 1] [--page-size 30]
  item <id>    Read one inspiration item detail by ID
  tags         List available inspiration tags
  publish      Publish local asset & prompt as a share link [--dry-run]
  share <id>   Create a share link for an existing cloud inspiration [--expire 3days|forever] [--dry-run]
`;

module.exports = {
  run,
  parseInspirationFlags,
};
