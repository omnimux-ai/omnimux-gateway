/**
 * Read-only multi-platform research & opening caption extraction commands.
 *
 * Routes:
 * - POST /api/research/v1/transcript
 * - POST /api/research/v1/search
 * - POST /api/research/v1/channel
 * - POST /api/research/v1/comments
 * - POST /api/research/v1/video
 */

const fs = require("fs");
const path = require("path");
const crypto = require("crypto");
const { ApiError, NetworkError, UsageError } = require("../lib/errors");

const SEARCH_PLATFORMS = new Set(["yt", "youtube", "tt", "tiktok", "rd", "reddit", "x", "twitter", "xhs", "xiaohongshu", "rednote", "dy", "douyin", "ig", "instagram"]);
const CHANNEL_PLATFORMS = new Set(["yt", "youtube", "tt", "tiktok", "x", "twitter", "dy", "douyin", "xhs", "xiaohongshu", "rednote", "ig", "instagram"]);
const SEARCH_RANGES = new Set(["7d", "30d", "all"]);
const SEARCH_SORTS = new Set(["views", "likes", "recent"]);
const RESEARCH_REQUEST_OPTS = { timeoutMs: 90000, noRetry: true };
const MAX_VIDEO_DOWNLOAD_BYTES = 200 * 1024 * 1024;
const VIDEO_DOWNLOAD_TIMEOUT_MS = 300000;

function parseBoolOption(raw, flagName) {
  if (raw === undefined || raw === true || raw === "") return true;
  const v = String(raw).trim().toLowerCase();
  if (v === "true" || v === "1" || v === "yes") return true;
  if (v === "false" || v === "0" || v === "no") return false;
  throw new UsageError(`${flagName} must be a boolean`, { param: flagName });
}

function parseIntOption(raw, flagName, minVal, maxVal) {
  const str = String(raw).trim();
  if (!/^-?\d+$/.test(str)) {
    throw new UsageError(`${flagName} must be an integer between ${minVal} and ${maxVal}`, { param: flagName });
  }
  const num = Number(str);
  if (!Number.isSafeInteger(num) || num < minVal || num > maxVal) {
    throw new UsageError(`${flagName} must be between ${minVal} and ${maxVal}`, { param: flagName });
  }
  return num;
}

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseResearchFlags(args, globalFlags = {}) {
  const flags = {
    query: globalFlags.query,
    lang: globalFlags.language,
    limit: globalFlags.limit,
    dryRun: Boolean(globalFlags.dryRun),
  };
  const positional = [];

  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--platform") {
      flags.platform = takeValue(args, i, "--platform");
      i++;
    } else if (a.startsWith("--platform=")) {
      flags.platform = a.slice("--platform=".length);
    } else if (a === "--query" || a === "-q") {
      flags.query = takeValue(args, i, "--query");
      i++;
    } else if (a.startsWith("--query=")) {
      flags.query = a.slice("--query=".length);
    } else if (a === "--range") {
      flags.range = takeValue(args, i, "--range");
      i++;
    } else if (a.startsWith("--range=")) {
      flags.range = a.slice("--range=".length);
    } else if (a === "--sort") {
      flags.sort = takeValue(args, i, "--sort");
      i++;
    } else if (a.startsWith("--sort=")) {
      flags.sort = a.slice("--sort=".length);
    } else if (a === "--limit") {
      flags.limit = takeValue(args, i, "--limit");
      i++;
    } else if (a.startsWith("--limit=")) {
      flags.limit = a.slice("--limit=".length);
    } else if (a === "--handle") {
      flags.handle = takeValue(args, i, "--handle");
      i++;
    } else if (a.startsWith("--handle=")) {
      flags.handle = a.slice("--handle=".length);
    } else if (a === "--top") {
      flags.top = takeValue(args, i, "--top");
      i++;
    } else if (a.startsWith("--top=")) {
      flags.top = a.slice("--top=".length);
    } else if (a === "--head-sec") {
      flags.headSec = takeValue(args, i, "--head-sec");
      i++;
    } else if (a.startsWith("--head-sec=")) {
      flags.headSec = a.slice("--head-sec=".length);
    } else if (a === "--head-chars") {
      flags.headChars = takeValue(args, i, "--head-chars");
      i++;
    } else if (a.startsWith("--head-chars=")) {
      flags.headChars = a.slice("--head-chars=".length);
    } else if (a === "--lang" || a === "--language") {
      flags.lang = takeValue(args, i, "--lang");
      i++;
    } else if (a.startsWith("--lang=")) {
      flags.lang = a.slice("--lang=".length);
    } else if (a.startsWith("--language=")) {
      flags.lang = a.slice("--language=".length);
    } else if (a === "--asr-fallback") {
      flags.asrFallback = true;
    } else if (a.startsWith("--asr-fallback=")) {
      flags.asrFallback = parseBoolOption(a.slice("--asr-fallback=".length), "--asr-fallback");
    } else if (a === "--include-retweets") {
      flags.includeRetweets = true;
    } else if (a.startsWith("--include-retweets=")) {
      flags.includeRetweets = parseBoolOption(a.slice("--include-retweets=".length), "--include-retweets");
    } else if (a === "--quality") {
      flags.quality = takeValue(args, i, "--quality");
      i++;
    } else if (a.startsWith("--quality=")) {
      flags.quality = a.slice("--quality=".length);
    } else if (a === "--output") {
      flags.output = takeValue(args, i, "--output");
      i++;
    } else if (a.startsWith("--output=")) {
      flags.output = a.slice("--output=".length);
    } else if (a === "--overwrite") {
      flags.overwrite = true;
    } else if (a.startsWith("--overwrite=")) {
      flags.overwrite = parseBoolOption(a.slice("--overwrite=".length), "--overwrite");
    } else if (a === "--dry-run") {
      flags.dryRun = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag: ${a}`, { param: a });
    } else {
      positional.push(a);
    }
  }

  return { flags, positional };
}

function assertAllowedFlags(flags, allowed) {
  const check = [
    ["platform", "--platform"],
    ["query", "--query"],
    ["range", "--range"],
    ["sort", "--sort"],
    ["limit", "--limit"],
    ["handle", "--handle"],
    ["top", "--top"],
    ["headSec", "--head-sec"],
    ["headChars", "--head-chars"],
    ["lang", "--lang"],
    ["asrFallback", "--asr-fallback"],
    ["includeRetweets", "--include-retweets"],
    ["quality", "--quality"],
    ["output", "--output"],
    ["overwrite", "--overwrite"],
  ];
  for (const [prop, flagName] of check) {
    if (flags[prop] !== undefined && !allowed.includes(prop)) {
      throw new UsageError(`${flagName} is not supported for this research subcommand`, { param: flagName });
    }
  }
}

function unwrapPayload(res) {
  if (res && typeof res === "object" && "data" in res && res.data !== undefined) {
    return res.data;
  }
  return res;
}

function emitResearchSuccess(ctx, rawResponse) {
  const data = unwrapPayload(rawResponse);
  const cost = data && typeof data.cost_usd === "number" ? data.cost_usd : 0;
  ctx.out.ok(data, { cost_usd: cost });
}

async function handleTranscript(ctx, positional, flags) {
  assertAllowedFlags(flags, ["headSec", "headChars", "lang", "asrFallback"]);
  if (positional.length !== 1 || !String(positional[0]).trim()) {
    throw new UsageError("usage: omnimux research transcript <url> [--head-sec=15] [--head-chars=240] [--lang=auto] [--asr-fallback]", {
      param: "url",
      recovery: { command: "omnimux", args: ["schema", "research.transcript"] },
    });
  }
  const url = String(positional[0]).trim();
  const payload = {
    url,
    head_sec: flags.headSec !== undefined ? parseIntOption(flags.headSec, "--head-sec", 1, 120) : 15,
    head_chars: flags.headChars !== undefined ? parseIntOption(flags.headChars, "--head-chars", 20, 4000) : 240,
    lang: flags.lang !== undefined ? String(flags.lang).trim() || "auto" : "auto",
    asr_fallback: Boolean(flags.asrFallback),
    dry_run: Boolean(ctx.dryRun || flags.dryRun),
  };
  const res = await ctx.api("POST", "/api/research/v1/transcript", payload, null, RESEARCH_REQUEST_OPTS);
  emitResearchSuccess(ctx, res);
}

async function handleSearch(ctx, positional, flags) {
  assertAllowedFlags(flags, ["platform", "query", "range", "sort", "limit"]);
  if (positional.length > 0) {
    throw new UsageError("research search takes flags only (--platform and --query)");
  }
  const platform = String(flags.platform || "").trim().toLowerCase();
  if (!SEARCH_PLATFORMS.has(platform)) {
    throw new UsageError("--platform must be one of yt, tt, rd, x, xhs, dy, ig", {
      param: "--platform",
      recovery: { command: "omnimux", args: ["schema", "research.search"] },
    });
  }
  const query = String(flags.query || "").trim();
  if (!query) {
    throw new UsageError("--query is required", { param: "--query" });
  }
  const range = flags.range !== undefined ? String(flags.range).trim().toLowerCase() : "7d";
  if (!SEARCH_RANGES.has(range)) {
    throw new UsageError("--range must be one of 7d, 30d, all", { param: "--range" });
  }
  const sort = flags.sort !== undefined ? String(flags.sort).trim().toLowerCase() : "views";
  if (!SEARCH_SORTS.has(sort)) {
    throw new UsageError("--sort must be one of views, likes, recent", { param: "--sort" });
  }
  const limit = flags.limit !== undefined ? parseIntOption(flags.limit, "--limit", 1, 50) : 20;

  const payload = {
    platform,
    query,
    range,
    sort,
    limit,
    dry_run: Boolean(ctx.dryRun || flags.dryRun),
  };
  const res = await ctx.api("POST", "/api/research/v1/search", payload, null, RESEARCH_REQUEST_OPTS);
  emitResearchSuccess(ctx, res);
}

async function handleChannel(ctx, positional, flags) {
  assertAllowedFlags(flags, ["platform", "handle", "limit", "includeRetweets"]);
  if (positional.length > 0) {
    throw new UsageError("research channel takes flags only (--platform and --handle)");
  }
  const platform = String(flags.platform || "").trim().toLowerCase();
  if (!CHANNEL_PLATFORMS.has(platform)) {
    throw new UsageError("--platform must be one of yt, tt, x, dy, xhs, ig", {
      param: "--platform",
      recovery: { command: "omnimux", args: ["schema", "research.channel"] },
    });
  }
  const handle = String(flags.handle || "").trim();
  if (!handle) {
    throw new UsageError("--handle is required", { param: "--handle" });
  }
  const limit = flags.limit !== undefined ? parseIntOption(flags.limit, "--limit", 1, 50) : 20;
  const payload = {
    platform,
    handle,
    limit,
    include_retweets: Boolean(flags.includeRetweets),
    dry_run: Boolean(ctx.dryRun || flags.dryRun),
  };
  const res = await ctx.api("POST", "/api/research/v1/channel", payload, null, RESEARCH_REQUEST_OPTS);
  emitResearchSuccess(ctx, res);
}

async function handleComments(ctx, positional, flags) {
  assertAllowedFlags(flags, ["limit", "top"]);
  if (positional.length !== 1 || !String(positional[0]).trim()) {
    throw new UsageError("usage: omnimux research comments <url> [--limit=20] [--top=6]", {
      param: "url",
      recovery: { command: "omnimux", args: ["schema", "research.comments"] },
    });
  }
  const url = String(positional[0]).trim();
  const limit = flags.limit !== undefined ? parseIntOption(flags.limit, "--limit", 1, 100) : 20;
  const top = flags.top !== undefined ? parseIntOption(flags.top, "--top", 1, 50) : 6;
  const payload = {
    url,
    limit,
    top,
    dry_run: Boolean(ctx.dryRun || flags.dryRun),
  };
  const res = await ctx.api("POST", "/api/research/v1/comments", payload, null, RESEARCH_REQUEST_OPTS);
  emitResearchSuccess(ctx, res);
}

function validateVideoOutputPath(output, overwrite) {
  const target = path.resolve(output);
  try {
    const existing = fs.statSync(target);
    if (existing.isDirectory()) {
      throw new UsageError("--output must be a file path, not a directory", { param: "--output" });
    }
    if (!overwrite) {
      throw new UsageError("output already exists; choose another path or explicitly use --overwrite", {
        subtype: "output_exists",
        param: "--output",
      });
    }
  } catch (err) {
    if (err instanceof UsageError) {
      throw err;
    }
    if (err && err.code !== "ENOENT") {
      throw new UsageError("output path is not accessible", { param: "--output" });
    }
  }
  let parent;
  try {
    parent = fs.statSync(path.dirname(target));
  } catch {
    parent = null;
  }
  if (!parent || !parent.isDirectory()) {
    throw new UsageError("output directory does not exist", { param: "--output" });
  }
  return target;
}

async function downloadVideoToFile(ctx, downloadPath, target, overwrite) {
  const baseStr = ctx && ctx.auth && ctx.auth.baseUrl ? String(ctx.auth.baseUrl) : "";
  if (!baseStr) {
    throw new ApiError("gateway base URL is missing for video download", { subtype: "artifact_unavailable" });
  }
  let mediaUrl;
  let baseUrl;
  try {
    baseUrl = new URL(baseStr);
    mediaUrl = new URL(downloadPath, baseUrl);
  } catch {
    throw new ApiError("video download address is invalid", { subtype: "artifact_unavailable" });
  }
  if (
    mediaUrl.origin !== baseUrl.origin ||
    mediaUrl.pathname !== "/api/research/v1/media" ||
    !["http:", "https:"].includes(mediaUrl.protocol) ||
    mediaUrl.username ||
    mediaUrl.password
  ) {
    throw new ApiError("video download address is unsafe", { subtype: "artifact_unavailable" });
  }

  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), VIDEO_DOWNLOAD_TIMEOUT_MS);
  const interrupt = () => controller.abort();
  process.once("SIGINT", interrupt);
  process.once("SIGTERM", interrupt);

  const temp = path.join(path.dirname(target), `.${path.basename(target)}.omnimux-${crypto.randomUUID()}.part`);
  let file = null;
  let bytes = 0;
  let prefix = Buffer.alloc(0);

  try {
    const response = await fetch(mediaUrl.href, { redirect: "manual", signal: controller.signal });
    if ([301, 302, 303, 307, 308].includes(response.status)) {
      await response.body?.cancel();
      throw new ApiError("video media redirect is not allowed", { subtype: "artifact_unavailable" });
    }
    if (!response.ok) {
      await response.body?.cancel();
      throw new ApiError(
        response.status === 403 || response.status === 404 || response.status === 410
          ? "video media link is unavailable or expired"
          : "video media download failed",
        {
          subtype: [403, 404, 410].includes(response.status) ? "artifact_expired" : "download_failed",
          status: response.status,
          retryable: true,
        }
      );
    }
    if (response.status !== 200 || response.headers.has("content-range")) {
      await response.body?.cancel();
      throw new ApiError("video media response is partial or incomplete", { subtype: "artifact_invalid", status: response.status });
    }
    const contentType = (response.headers.get("content-type") || "").split(";")[0].trim().toLowerCase();
    if (!contentType.startsWith("video/")) {
      await response.body?.cancel();
      throw new ApiError("downloaded content type is not a video", { subtype: "artifact_invalid" });
    }
    const rawLength = response.headers.get("content-length");
    const expectedLength = rawLength === null ? null : Number(rawLength);
    if (expectedLength !== null && (!Number.isSafeInteger(expectedLength) || expectedLength < 1 || expectedLength > MAX_VIDEO_DOWNLOAD_BYTES)) {
      await response.body?.cancel();
      throw new ApiError("video length is outside the supported limit", { subtype: "artifact_invalid" });
    }
    if (!response.body) {
      throw new ApiError("video response has no media stream", { subtype: "artifact_invalid" });
    }

    file = await fs.promises.open(temp, "wx", 0o600);
    for await (const part of response.body) {
      const buffer = Buffer.from(part);
      bytes += buffer.length;
      if (bytes > MAX_VIDEO_DOWNLOAD_BYTES) {
        throw new ApiError("video exceeds download size limit", { subtype: "artifact_invalid" });
      }
      if (prefix.length < 16) {
        prefix = Buffer.concat([prefix, buffer.subarray(0, 16 - prefix.length)]);
      }
      let offset = 0;
      while (offset < buffer.length) {
        const written = await file.write(buffer, offset, buffer.length - offset);
        if (!written.bytesWritten) {
          throw new Error("short file write");
        }
        offset += written.bytesWritten;
      }
    }
    if (!bytes || (expectedLength !== null && bytes !== expectedLength) || prefix.length < 8 || prefix.subarray(4, 8).toString() !== "ftyp") {
      throw new ApiError("downloaded video file is incomplete or invalid MP4", { subtype: "artifact_invalid" });
    }
    await file.sync();
    await file.close();
    file = null;

    if (overwrite) {
      await fs.promises.rename(temp, target);
    } else {
      try {
        await fs.promises.link(temp, target);
      } catch (err) {
        if (err && err.code === "EEXIST") {
          throw new UsageError("output already exists; choose another path or explicitly use --overwrite", {
            subtype: "output_exists",
            param: "--output",
          });
        }
        throw err;
      }
      await fs.promises.unlink(temp);
    }
    return { saved_path: target, saved_bytes: bytes };
  } catch (err) {
    if (err && err.type) {
      throw err;
    }
    throw new NetworkError("video download was interrupted", {
      subtype: err && err.name === "AbortError" ? "timeout" : "download_interrupted",
    });
  } finally {
    clearTimeout(timer);
    process.removeListener("SIGINT", interrupt);
    process.removeListener("SIGTERM", interrupt);
    if (file) {
      await file.close().catch(() => {});
    }
    await fs.promises.unlink(temp).catch(() => {});
  }
}

async function handleVideo(ctx, positional, flags) {
  assertAllowedFlags(flags, ["quality", "output", "overwrite"]);
  if (positional.length !== 1 || !String(positional[0]).trim()) {
    throw new UsageError("usage: omnimux research video <url> [--quality=highest|default|<spec>] [--output=<file>] [--overwrite]", {
      param: "url",
      recovery: { command: "omnimux", args: ["schema", "research.video"] },
    });
  }
  const url = String(positional[0]).trim();
  const quality = flags.quality !== undefined ? String(flags.quality).trim() : "highest";
  if (!quality || !/^[A-Za-z0-9_-]{1,32}$/.test(quality)) {
    throw new UsageError("--quality must be highest, default, or a valid spec token", { param: "--quality" });
  }
  const dryRun = Boolean(ctx.dryRun || flags.dryRun);
  const hasOutputFlag = flags.output !== undefined;
  const output = hasOutputFlag ? String(flags.output).trim() : "";
  if (hasOutputFlag && !output) {
    throw new UsageError("--output requires a file path", { param: "--output" });
  }
  const overwrite = Boolean(flags.overwrite);
  let resolvedTarget = "";
  if (output && !dryRun) {
    resolvedTarget = validateVideoOutputPath(output, overwrite);
  }

  const payload = {
    url,
    quality,
    dry_run: dryRun,
  };
  const res = await ctx.api("POST", "/api/research/v1/video", payload, null, RESEARCH_REQUEST_OPTS);
  if (resolvedTarget && !dryRun) {
    const data = unwrapPayload(res);
    if (!data || typeof data.download_url !== "string" || !data.download_url) {
      throw new ApiError("video download link is missing", { subtype: "artifact_unavailable" });
    }
    const saved = await downloadVideoToFile(ctx, data.download_url, resolvedTarget, overwrite);
    data.saved_path = saved.saved_path;
    data.saved_bytes = saved.saved_bytes;
  }
  emitResearchSuccess(ctx, res);
}

async function run(ctx) {
  const args = Array.isArray(ctx.args) ? ctx.args : [];
  const sub = args[0];
  if (!sub || sub === "help") {
    throw new UsageError("usage: omnimux research <transcript|search|channel|comments|video> [options]", {
      subtype: "invalid_argument",
      hint: "run `omnimux schema` to inspect research subcommands and flags",
      recovery: { command: "omnimux", args: ["schema"] },
    });
  }
  const { flags, positional } = parseResearchFlags(args.slice(1), ctx.flags);

  switch (sub) {
    case "transcript":
      await handleTranscript(ctx, positional, flags);
      return;
    case "search":
      await handleSearch(ctx, positional, flags);
      return;
    case "channel":
      await handleChannel(ctx, positional, flags);
      return;
    case "comments":
      await handleComments(ctx, positional, flags);
      return;
    case "video":
      await handleVideo(ctx, positional, flags);
      return;
    default:
      throw new UsageError(`unknown research subcommand: ${sub} (available: transcript, search, channel, comments, video)`, {
        subtype: "unknown_command",
        recovery: { command: "omnimux", args: ["schema"] },
      });
  }
}

module.exports = {
  run,
  parseResearchFlags,
};
