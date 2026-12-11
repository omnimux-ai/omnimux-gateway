/**
 * Read-only multi-platform research & opening caption extraction commands.
 *
 * Routes:
 * - POST /api/research/v1/transcript
 * - POST /api/research/v1/search
 * - POST /api/research/v1/channel
 * - POST /api/research/v1/comments
 */

const { UsageError } = require("../lib/errors");

const SEARCH_PLATFORMS = new Set(["yt", "youtube", "tt", "tiktok", "rd", "reddit", "x", "twitter", "xhs", "xiaohongshu", "rednote", "dy", "douyin", "ig", "instagram"]);
const CHANNEL_PLATFORMS = new Set(["yt", "youtube", "tt", "tiktok", "x", "twitter", "dy", "douyin", "xhs", "xiaohongshu", "rednote", "ig", "instagram"]);
const SEARCH_RANGES = new Set(["7d", "30d", "all"]);
const SEARCH_SORTS = new Set(["views", "likes", "recent"]);
const RESEARCH_REQUEST_OPTS = { timeoutMs: 90000, noRetry: true };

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

async function run(ctx) {
  const args = Array.isArray(ctx.args) ? ctx.args : [];
  const sub = args[0];
  if (!sub || sub === "help") {
    throw new UsageError("usage: omnimux research <transcript|search|channel|comments> [options]", {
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
    default:
      throw new UsageError(`unknown research subcommand: ${sub} (available: transcript, search, channel, comments)`, {
        subtype: "unknown_command",
        recovery: { command: "omnimux", args: ["schema"] },
      });
  }
}

module.exports = {
  run,
  parseResearchFlags,
};
