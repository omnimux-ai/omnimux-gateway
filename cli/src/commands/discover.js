/**
 * omnimux discover — search gateway models and built-in CLI capabilities
 * with measured health status and pricing metadata.
 */

const { resolveBaseUrl } = require("../lib/config");
const { resolveAccessToken } = require("../lib/secrets");
const { resolveUserId } = require("../lib/config");
const { apiRequest } = require("../lib/http");
const { UsageError } = require("../lib/errors");
const { listLeaves } = require("../lib/registry");

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseDiscoverFlags(args, globalFlags = {}) {
  const flags = {
    query: globalFlags.query ? String(globalFlags.query).trim() : "",
    family: "",
    tag: "",
    limit: globalFlags.limit !== undefined ? Number(globalFlags.limit) : 15,
    includeUnavailable: Boolean(globalFlags.includeUnavailable),
    cliOnly: Boolean(globalFlags.cliOnly),
    modelsOnly: Boolean(globalFlags.modelsOnly),
  };
  const positional = [];
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--query" || a === "-q") {
      flags.query = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--query=")) {
      flags.query = a.slice("--query=".length).trim();
    } else if (a === "--family") {
      flags.family = String(takeValue(args, i, "--family")).trim().toLowerCase();
      i++;
    } else if (a.startsWith("--family=")) {
      flags.family = a.slice("--family=".length).trim().toLowerCase();
    } else if (a === "--tag") {
      flags.tag = String(takeValue(args, i, "--tag")).trim().toLowerCase();
      i++;
    } else if (a.startsWith("--tag=")) {
      flags.tag = a.slice("--tag=".length).trim().toLowerCase();
    } else if (a === "--limit" || a === "-l") {
      flags.limit = Number(takeValue(args, i, a));
      i++;
    } else if (a.startsWith("--limit=")) {
      flags.limit = Number(a.slice("--limit=".length));
    } else if (a === "--include-unavailable" || a === "-u") {
      flags.includeUnavailable = true;
    } else if (a === "--cli-only") {
      flags.cliOnly = true;
    } else if (a === "--models-only") {
      flags.modelsOnly = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for discover: ${a}`, { param: a });
    } else {
      positional.push(a);
    }
  }
  if (!flags.query && positional.length > 0) {
    flags.query = positional.join(" ").trim();
  }
  if (!Number.isInteger(flags.limit) || flags.limit < 1 || flags.limit > 50) {
    throw new UsageError("--limit must be an integer between 1 and 50", { param: "--limit" });
  }
  if (flags.cliOnly && flags.modelsOnly) {
    throw new UsageError("--cli-only and --models-only cannot be used together");
  }
  return flags;
}

function classifyFamily(modelRow) {
  const tags = String(modelRow.tags || "").toLowerCase();
  const name = String(modelRow.model_name || "").toLowerCase();
  if (tags.includes("social-data") || tags.includes("ecommerce") || name.includes("jina-reader") || name.includes("reader")) {
    return "data";
  }
  if (tags.includes("video")) return "video";
  if (tags.includes("image")) return "image";
  if (tags.includes("audio") || tags.includes("tts") || tags.includes("asr") || tags.includes("music") || tags.includes("speech")) {
    return "audio";
  }
  if (tags.includes("text")) return "text";
  return "other";
}

function summarizeHealth(perfRow) {
  if (!perfRow || typeof perfRow !== "object") {
    return { status: "unknown", success_rate: null, avg_latency_ms: null, avg_tps: null };
  }
  const series = Array.isArray(perfRow.recent_success_series) ? perfRow.recent_success_series : [];
  const latestRate = series.length > 0 && typeof series[series.length - 1]?.success_rate === "number"
    ? series[series.length - 1].success_rate
    : null;
  const overallRate = typeof perfRow.success_rate === "number" ? perfRow.success_rate : null;
  const effective = latestRate !== null ? latestRate : overallRate;

  let status = "unknown";
  if (effective !== null) {
    if (effective >= 95) status = "healthy";
    else if (effective >= 80) status = "stable";
    else if (effective > 0) status = "degraded";
    else status = "outage";
  }
  return {
    status,
    success_rate: overallRate,
    latest_success_rate: latestRate,
    avg_latency_ms: typeof perfRow.avg_latency_ms === "number" ? perfRow.avg_latency_ms : null,
    avg_tps: typeof perfRow.avg_tps === "number" ? perfRow.avg_tps : null,
  };
}

function healthRank(status) {
  switch (status) {
    case "healthy":
      return 4;
    case "stable":
      return 3;
    case "unknown":
      return 2;
    case "degraded":
      return 1;
    case "outage":
      return 0;
    default:
      return 2;
  }
}

function buildModelNextStep(modelId) {
  if (modelId === "jina-reader-v1" || modelId.includes("reader")) {
    return `omnimux read <url> --model=${modelId} --dry-run --pretty`;
  }
  return `omnimux inspect ${modelId} --pretty`;
}

function scoreCandidate(candidate, queryTokens, rawQuery) {
  if (queryTokens.length === 0) return 1;
  const idLower = String(candidate.id || "").toLowerCase();
  const descLower = String(candidate.description || "").toLowerCase();
  const tagsLower = Array.isArray(candidate.tags)
    ? candidate.tags.join(" ").toLowerCase()
    : String(candidate.tags || "").toLowerCase();
  const famLower = String(candidate.family || "").toLowerCase();
  const examplesLower = Array.isArray(candidate.examples) ? candidate.examples.join(" ").toLowerCase() : "";

  let score = 0;
  if (idLower === rawQuery) score += 20;
  else if (idLower.includes(rawQuery)) score += 10;

  let matchedTokens = 0;
  for (const tok of queryTokens) {
    let tokScore = 0;
    if (idLower.includes(tok)) tokScore += 6;
    if (tagsLower.includes(tok)) tokScore += 4;
    if (famLower.includes(tok)) tokScore += 3;
    if (descLower.includes(tok)) tokScore += 2;
    if (examplesLower.includes(tok)) tokScore += 1;
    if (tokScore > 0) {
      matchedTokens++;
      score += tokScore;
    }
  }
  if (matchedTokens === queryTokens.length && queryTokens.length > 1) {
    score += 5;
  }
  return score;
}

async function fetchCatalogSources(ctx) {
  const baseUrl = (ctx.auth && ctx.auth.baseUrl) || resolveBaseUrl(ctx.flags.baseUrl).value;
  if (!baseUrl) {
    return { models: [], perfByModel: new Map(), userModelIds: new Set() };
  }
  const tok = resolveAccessToken().value;
  const uid = resolveUserId().value;
  const optAuth = tok && uid ? { baseUrl, accessToken: tok, userId: uid } : { baseUrl, accessToken: "", userId: "" };
  const anonAuth = { baseUrl, accessToken: "", userId: "" };
  const callApi = ctx.api
    ? (m, p) => ctx.api(m, p)
    : async (m, p) => {
        try {
          return await apiRequest(optAuth, m, p);
        } catch (err) {
          if (optAuth.accessToken && (err?.status === 401 || err?.status === 403)) {
            return await apiRequest(anonAuth, m, p);
          }
          throw err;
        }
      };

  const [pricingRes, perfRes] = await Promise.allSettled([
    callApi("GET", "/api/pricing"),
    callApi("GET", "/api/perf-metrics/summary"),
  ]);

  const models = pricingRes.status === "fulfilled" && Array.isArray(pricingRes.value?.data)
    ? pricingRes.value.data
    : [];

  const perfByModel = new Map();
  if (perfRes.status === "fulfilled" && Array.isArray(perfRes.value?.data?.models)) {
    for (const row of perfRes.value.data.models) {
      if (row && row.model_name) perfByModel.set(String(row.model_name), row);
    }
  }

  // Optional user models check merges specialty groups (e.g. data-reader) if signed in.
  const userModelIds = new Set();
  try {
    const tok = resolveAccessToken().value;
    const uid = resolveUserId().value;
    if (ctx.api && ctx.auth && ctx.auth.accessToken) {
      const um = await ctx.api("GET", "/api/user/models");
      for (const m of (Array.isArray(um?.data) ? um.data : [])) userModelIds.add(String(m));
    } else if (tok && uid) {
      const um = await apiRequest({ baseUrl, accessToken: tok, userId: uid }, "GET", "/api/user/models");
      for (const m of (Array.isArray(um?.data) ? um.data : [])) userModelIds.add(String(m));
    }
  } catch {
    // Best-effort only when PAT lacks profile:read or is unset.
  }

  return { models, perfByModel, userModelIds };
}

async function run(ctx) {
  const opts = parseDiscoverFlags(ctx.args, ctx.flags);
  const { models, perfByModel, userModelIds } = opts.cliOnly
    ? { models: [], perfByModel: new Map(), userModelIds: new Set() }
    : await fetchCatalogSources(ctx);

  const candidates = [];
  const seenModels = new Set();

  if (!opts.cliOnly) {
    for (const row of models) {
      const id = String(row.model_name || "").trim();
      if (!id) continue;
      seenModels.add(id);
      const family = classifyFamily(row);
      const tags = String(row.tags || "")
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const health = summarizeHealth(perfByModel.get(id));
      candidates.push({
        kind: "model",
        id,
        family,
        tags,
        groups: Array.isArray(row.enable_groups) ? row.enable_groups : [],
        description: String(row.description || "").trim(),
        health,
        pricing: {
          quota_type: row.quota_type ?? null,
          model_price: row.model_price ?? null,
          model_ratio: row.model_ratio ?? null,
        },
        next_step: buildModelNextStep(id),
      });
    }

    for (const id of userModelIds) {
      if (seenModels.has(id)) continue;
      const health = summarizeHealth(perfByModel.get(id));
      const family = classifyFamily({ model_name: id, tags: id.includes("reader") ? "data" : "" });
      candidates.push({
        kind: "model",
        id,
        family,
        tags: [],
        groups: [],
        description: "",
        health,
        pricing: null,
        next_step: buildModelNextStep(id),
      });
    }
  }

  if (!opts.modelsOnly) {
    for (const leaf of listLeaves()) {
      if (["help", "schema", "login", "login.status", "logout", "config", "update"].includes(leaf.name)) {
        continue;
      }
      candidates.push({
        kind: "cli",
        id: leaf.name,
        family: "cli",
        tags: [leaf.risk || "read", leaf.auth || "full"],
        groups: [],
        description: leaf.description || "",
        health: { status: "healthy", success_rate: null, avg_latency_ms: null, avg_tps: null },
        pricing: null,
        examples: leaf.examples || [],
        next_step: `omnimux schema ${leaf.name} --pretty`,
      });
    }
  }

  const rawQuery = opts.query.toLowerCase();
  const queryTokens = rawQuery.split(/\s+/).filter(Boolean);

  const scored = [];
  for (const item of candidates) {
    if (!opts.includeUnavailable && item.health.status === "outage") continue;
    if (opts.family && item.family !== opts.family) continue;
    if (opts.tag && !item.tags.some((t) => t.toLowerCase().includes(opts.tag))) continue;
    const score = scoreCandidate(item, queryTokens, rawQuery);
    if (queryTokens.length > 0 && score === 0) continue;
    scored.push({ item, score });
  }

  scored.sort((a, b) => {
    const outDiff = (a.item.health.status === "outage" ? 1 : 0) - (b.item.health.status === "outage" ? 1 : 0);
    if (outDiff !== 0) return outDiff;
    if (b.score !== a.score) return b.score - a.score;
    const hDiff = healthRank(b.item.health.status) - healthRank(a.item.health.status);
    if (hDiff !== 0) return hDiff;
    return String(a.item.id).localeCompare(String(b.item.id));
  });

  const sliced = scored.slice(0, opts.limit).map(({ item, score }) => ({
    ...item,
    score,
  }));

  ctx.out.ok({
    query: opts.query,
    total_matches: scored.length,
    returned: sliced.length,
    include_unavailable: opts.includeUnavailable,
    items: sliced,
  });
}

module.exports = {
  run,
  parseDiscoverFlags,
  summarizeHealth,
  classifyFamily,
};
