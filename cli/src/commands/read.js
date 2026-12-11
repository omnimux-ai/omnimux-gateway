/**
 * omnimux read <url> — convert any public webpage URL into LLM-ready Markdown or
 * structured JSON via OmniMux's `/v1/reader` endpoint (`jina-reader-v1`).
 */

const fs = require("fs");
const path = require("path");
const { UsageError } = require("../lib/errors");
const { relayRequest } = require("../lib/relay");
const { sanitize } = require("../lib/mask");
const { sanitizeDeep } = require("../lib/output");

const DEFAULT_READER_MODEL = "jina-reader-v1";

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseReadFlags(args, globalFlags = {}) {
  const opts = {
    url: "",
    model: globalFlags.model ? String(globalFlags.model).trim() : DEFAULT_READER_MODEL,
    returnFormat: "markdown",
    retainImages: undefined,
    targetSelector: undefined,
    removeSelector: undefined,
    waitForSelector: undefined,
    timeout: globalFlags.timeout !== undefined ? String(globalFlags.timeout) : undefined,
    withLinksSummary: Boolean(globalFlags.withLinksSummary),
    withImagesSummary: Boolean(globalFlags.withImagesSummary),
    withGeneratedAlt: Boolean(globalFlags.withGeneratedAlt),
    noCache: Boolean(globalFlags.noCache),
    respondWith: undefined,
    tokenId: undefined,
    output: undefined,
    dryRun: Boolean(globalFlags.dryRun),
  };

  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--url") {
      opts.url = String(takeValue(args, i, "--url")).trim();
      i++;
    } else if (a.startsWith("--url=")) {
      opts.url = a.slice("--url=".length).trim();
    } else if (a === "--model" || a === "-m") {
      opts.model = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--model=")) {
      opts.model = a.slice("--model=".length).trim();
    } else if (a === "--format" || a === "--return-format") {
      opts.returnFormat = String(takeValue(args, i, a)).trim().toLowerCase();
      i++;
    } else if (a.startsWith("--format=")) {
      opts.returnFormat = a.slice("--format=".length).trim().toLowerCase();
    } else if (a.startsWith("--return-format=")) {
      opts.returnFormat = a.slice("--return-format=".length).trim().toLowerCase();
    } else if (a === "--retain-images") {
      opts.retainImages = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--retain-images=")) {
      opts.retainImages = a.slice("--retain-images=".length).trim();
    } else if (a === "--target-selector") {
      opts.targetSelector = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--target-selector=")) {
      opts.targetSelector = a.slice("--target-selector=".length).trim();
    } else if (a === "--remove-selector") {
      opts.removeSelector = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--remove-selector=")) {
      opts.removeSelector = a.slice("--remove-selector=".length).trim();
    } else if (a === "--wait-for-selector") {
      opts.waitForSelector = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--wait-for-selector=")) {
      opts.waitForSelector = a.slice("--wait-for-selector=".length).trim();
    } else if (a === "--timeout") {
      opts.timeout = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--timeout=")) {
      opts.timeout = a.slice("--timeout=".length).trim();
    } else if (a === "--respond-with") {
      opts.respondWith = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--respond-with=")) {
      opts.respondWith = a.slice("--respond-with=".length).trim();
    } else if (a === "--token-id") {
      opts.tokenId = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--token-id=")) {
      opts.tokenId = a.slice("--token-id=".length).trim();
    } else if (a === "--output" || a === "-o") {
      opts.output = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--output=")) {
      opts.output = a.slice("--output=".length).trim();
    } else if (a === "--with-links-summary") {
      opts.withLinksSummary = true;
    } else if (a === "--with-images-summary") {
      opts.withImagesSummary = true;
    } else if (a === "--with-generated-alt") {
      opts.withGeneratedAlt = true;
    } else if (a === "--no-cache") {
      opts.noCache = true;
    } else if (a === "--dry-run") {
      opts.dryRun = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for read: ${a}`, { param: a });
    } else if (!opts.url) {
      opts.url = a.trim();
    }
  }

  if (!opts.url) {
    throw new UsageError("usage: omnimux read <url> [--format=markdown|json] [--dry-run]", { param: "url" });
  }
  let parsed;
  try {
    parsed = new URL(opts.url);
  } catch {
    throw new UsageError("url must be a valid http or https URL", { param: "url" });
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new UsageError("url must start with http:// or https://", { param: "url" });
  }
  if (opts.returnFormat !== "markdown" && opts.returnFormat !== "json") {
    throw new UsageError("--format must be markdown or json", { param: "--format" });
  }
  if (!opts.model) opts.model = DEFAULT_READER_MODEL;
  return opts;
}

function buildReaderBody(opts) {
  const body = {
    model: opts.model,
    url: opts.url,
    return_format: opts.returnFormat,
  };
  if (opts.retainImages) body.retain_images = opts.retainImages;
  if (opts.targetSelector) body.target_selector = opts.targetSelector;
  if (opts.removeSelector) body.remove_selector = opts.removeSelector;
  if (opts.waitForSelector) body.wait_for_selector = opts.waitForSelector;
  if (opts.timeout) body.timeout = opts.timeout;
  if (opts.withLinksSummary) body.with_links_summary = true;
  if (opts.withImagesSummary) body.with_images_summary = true;
  if (opts.withGeneratedAlt) body.with_generated_alt = true;
  if (opts.noCache) body.no_cache = true;
  if (opts.respondWith) body.respond_with = opts.respondWith;
  return body;
}

async function run(ctx) {
  const opts = parseReadFlags(ctx.args, ctx.flags);
  const body = buildReaderBody(opts);

  if (ctx.dryRun || opts.dryRun) {
    ctx.out.ok({
      dry_run: true,
      endpoint: "/v1/reader",
      method: "POST",
      model: opts.model,
      body,
      cost_usd: 0,
    });
    return;
  }

  if (opts.output) {
    const parent = path.dirname(path.resolve(opts.output));
    if (!fs.existsSync(parent)) {
      throw new UsageError(`output parent directory does not exist: ${parent}`, { param: "--output" });
    }
  }

  const res = await relayRequest(ctx, "POST", "/v1/reader", body, {
    tokenId: opts.tokenId,
    model: opts.model,
    groups: ["data-reader", "auto", "default"],
    timeoutMs: opts.timeout && Number(opts.timeout) > 0 ? (Number(opts.timeout) + 15) * 1000 : 90000,
  });

  const content = res.json !== null ? res.json : res.text;
  let savedTo = null;
  if (opts.output) {
    const serialized = typeof content === "string"
      ? sanitize(content)
      : JSON.stringify(sanitizeDeep(content), null, 2) + "\n";
    fs.writeFileSync(opts.output, serialized, "utf8");
    savedTo = opts.output;
  }

  ctx.out.ok({
    url: opts.url,
    model: opts.model,
    return_format: opts.returnFormat,
    request_id: res.requestId || null,
    content,
    ...(savedTo ? { saved_to: savedTo } : {}),
  });
}

module.exports = { run, parseReadFlags, buildReaderBody };
