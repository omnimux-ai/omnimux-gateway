const { ApiError, UsageError } = require("../lib/errors");
const { TOKEN, USAGES, listAssets, requestCatalog, validateReference } = require("../lib/asset-catalog");

const ACTIONS = ["catalog", "list", "get", "collections", "resolve"];
const FACET_KEY = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const LIST_NAMES = {
  "catalog-version": "version", "query": "q", "category": "category", "subcategory": "subcategory",
  "usage": "usage", "media-type": "media_type", "variant": "variant", "modality": "modality",
  "collection": "collection", "market": "market", "page": "page", "page-size": "page_size",
};

function parseFacetFilters(value) {
  let facets;
  try {
    facets = JSON.parse(value);
  } catch {
    throw new UsageError("--facets requires a JSON object");
  }
  if (facets === null || typeof facets !== "object" || Array.isArray(facets)) {
    throw new UsageError("--facets requires a JSON object");
  }
  const entries = Object.entries(facets);
  if (entries.some(([key, filter]) => !FACET_KEY.test(key) || typeof filter !== "string" || !filter.trim())) {
    throw new UsageError("--facets requires valid attribute names and non-empty string values");
  }
  return entries.map(([key, filter]) => [`facet.${key}`, filter]);
}

function readFlags(args, accepted, globalFlags, supportsFacets) {
  const flags = Object.fromEntries(Object.entries(globalFlags).filter(([, value]) => value !== undefined));
  const positional = [];
  for (let i = 0; i < args.length; i++) {
    const arg = args[i];
    if (!arg.startsWith("-")) {
      positional.push(arg);
      continue;
    }
    const start = arg.indexOf("=");
    const name = arg.slice(2, start < 0 ? undefined : start);
    const facet = supportsFacets && name.startsWith("facet.") && FACET_KEY.test(name.slice("facet.".length));
    const facetObject = supportsFacets && name === "facets";
    if (!arg.startsWith("--") || (!accepted.includes(name) && !facet && !facetObject)) {
      throw new UsageError(`unknown assets flag: --${name}`);
    }
    const value = start < 0 ? args[++i] : arg.slice(start + 1);
    if (!value?.trim() || (start < 0 && value.startsWith("--"))) throw new UsageError(`missing value for --${name}`);
    if (facetObject) {
      for (const [key, filter] of parseFacetFilters(value)) flags[key] = filter;
    } else {
      flags[name] = value;
    }
  }
  if (Object.entries(flags).some(([key, value]) =>
    (!accepted.includes(key) && !key.startsWith("facet.")) || !value.trim() || value.startsWith("--")
  )) {
    throw new UsageError("invalid flags for this assets command");
  }
  return { flags, positional };
}

async function run(ctx) {
  const [action = "catalog", ...rest] = ctx.args;
  if (!ACTIONS.includes(action)) throw new UsageError("usage: omnimux assets catalog|list|get|collections|resolve");
  // The global parser consumes these options even when the last value is missing.
  for (const name of ["query", "category"]) {
    if (Object.hasOwn(ctx.flags, name) && ctx.flags[name] === undefined) {
      throw new UsageError(`missing value for --${name}`);
    }
  }
  const isList = action === "list";
  const accepted = isList ? Object.keys(LIST_NAMES) : action === "resolve" ? ["revision", "variant", "usage"]
    : ["catalog-version"];
  const { flags, positional } = readFlags(rest, accepted, {
    query: ctx.flags.query, category: ctx.flags.category, "page-size": ctx.flags.pageSize,
  }, isList);
  const needsID = action === "get" || action === "resolve";
  if (positional.length !== Number(needsID) || (needsID && !TOKEN.test(positional[0]))) {
    throw new UsageError(needsID ? "provide exactly one valid asset ID" : "unexpected positional argument");
  }

  if (isList) {
    for (const key of ["page", "page-size"]) {
      const value = flags[key];
      if (value && (!/^[1-9]\d*$/.test(value) || !Number.isSafeInteger(Number(value)) ||
        (key === "page-size" && Number(value) > 60))) {
        throw new UsageError(`invalid --${key}`);
      }
    }
    if (flags.usage && flags.usage !== "browse" && !USAGES.includes(flags.usage)) throw new UsageError("unsupported --usage");
    if (flags.market && !["cn", "non-cn"].includes(flags.market)) throw new UsageError("unsupported --market");
    if (flags["media-type"] && !["image", "video", "audio", "other"].includes(flags["media-type"])) {
      throw new UsageError("unsupported --media-type");
    }
    const filters = Object.fromEntries(Object.entries(flags).map(([key, value]) => [LIST_NAMES[key] ?? key, value]));
    try {
      ctx.out.ok(await listAssets(ctx.api, filters));
    } catch (error) {
      if (error.status !== 409 || !filters.version) throw error;
      const retry = Object.entries(flags).filter(([key]) => key !== "page" && key !== "catalog-version")
        .map(([name, value]) => `--${name}=${value}`);
      if (ctx.flags.baseUrl) {
        const base = new URL(ctx.flags.baseUrl);
        if (!base.username && !base.password && !base.search && !base.hash) {
          retry.push(`--base-url=${base.href}`);
        }
      }
      if (ctx.flags.noAutoUpdate) retry.push("--no-auto-update");
      throw new ApiError("public asset catalog changed during pagination", {
        subtype: "catalog_version_changed", status: 409, requestId: error.requestId,
        hint: "discard previous pages and restart the search from page 1",
        recovery: { command: "omnimux", args: ["assets", "list", ...retry] },
      });
    }
    return;
  }

  if (action === "resolve") {
    const item = validateReference({
      asset_id: positional[0], revision: flags.revision, variant: flags.variant, usage: flags.usage,
    });
    const data = await requestCatalog(ctx.api, "POST", "/resolve", { surface: "cli", items: [item] });
    if (!Array.isArray(data.items) || data.items.length !== 1 || data.items[0]?.revision !== item.revision ||
      (item.variant !== undefined && data.items[0].variant !== item.variant) || typeof data.items[0].url !== "string") {
      throw new ApiError("public asset resolver returned an invalid reference", { subtype: "invalid_response" });
    }
    ctx.out.ok(data);
    return;
  }

  const query = new URLSearchParams({ surface: "cli" });
  if (flags["catalog-version"]) query.set("version", flags["catalog-version"]);
  const path = action === "get" ? "/items/" + encodeURIComponent(positional[0]) : "/" + action;
  ctx.out.ok(await requestCatalog(ctx.api, "GET", path + "?" + query));
}

module.exports = { ACTIONS, run };
