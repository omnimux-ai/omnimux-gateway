/**
 * omnimux inspect <model> — retrieve live capability contract, pricing, and
 * measured health metrics for a gateway model.
 */

const { resolveBaseUrl, resolveUserId } = require("../lib/config");
const { resolveAccessToken } = require("../lib/secrets");
const { apiRequest } = require("../lib/http");
const { UsageError } = require("../lib/errors");
const { summarizeHealth } = require("./discover");

function parseInspectArgs(args, globalFlags = {}) {
  let model = globalFlags.model ? String(globalFlags.model).trim() : "";
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--model" || a === "-m") {
      if (i + 1 >= args.length) throw new UsageError("--model requires a value", { param: "--model" });
      model = String(args[++i]).trim();
    } else if (a.startsWith("--model=")) {
      model = a.slice("--model=".length).trim();
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for inspect: ${a}`, { param: a });
    } else if (!model) {
      model = a.trim();
    }
  }
  if (!model) {
    throw new UsageError("usage: omnimux inspect <model>", { param: "model" });
  }
  return { model };
}

function suggestExamples(model, contract) {
  const family = contract && contract.family ? String(contract.family) : "";
  const endpoints = Array.isArray(contract?.endpoints) ? contract.endpoints : [];
  const primaryPath = endpoints[0] && endpoints[0].path ? String(endpoints[0].path) : "";
  if (primaryPath === "/v1/reader" || model.includes("reader")) {
    return [
      `omnimux read https://example.com --model=${model} --dry-run --pretty`,
      `omnimux read https://example.com --model=${model} --format=markdown --pretty`,
    ];
  }
  if (family === "data") {
    return [
      `omnimux run ${model} -i '{"query":"ai"}' --dry-run --pretty`,
      `omnimux run ${model} -i '{"query":"ai"}' --pretty`,
    ];
  }
  return [
    `omnimux run ${model} -i '{"prompt":"..."}' --dry-run --pretty`,
    `omnimux run ${model} -i '{"prompt":"..."}' --pretty`,
  ];
}

async function run(ctx) {
  const { model } = parseInspectArgs(ctx.args, ctx.flags);
  const baseUrl = (ctx.auth && ctx.auth.baseUrl) || resolveBaseUrl(ctx.flags.baseUrl).value;
  const tok = resolveAccessToken().value;
  const uid = resolveUserId().value;
  const optAuth = tok && uid ? { baseUrl, accessToken: tok, userId: uid } : { baseUrl, accessToken: "", userId: "" };
  const anonAuth = { baseUrl, accessToken: "", userId: "" };
  const callApi = ctx.api || (async (m, p) => {
    try {
      return await apiRequest(optAuth, m, p);
    } catch (err) {
      if (optAuth.accessToken && (err?.status === 401 || err?.status === 403)) {
        return await apiRequest(anonAuth, m, p);
      }
      throw err;
    }
  });

  const [contractRes, pricingRes, perfRes] = await Promise.allSettled([
    callApi("GET", `/api/model_contract/${encodeURIComponent(model)}`),
    callApi("GET", "/api/pricing"),
    callApi("GET", "/api/perf-metrics/summary"),
  ]);

  let contract = null;
  if (contractRes.status === "fulfilled") {
    contract = contractRes.value?.data?.contract || contractRes.value?.contract || null;
  } else if (contractRes.reason && pricingRes.status !== "fulfilled") {
    throw contractRes.reason;
  }

  let pricingRow = null;
  if (pricingRes.status === "fulfilled" && Array.isArray(pricingRes.value?.data)) {
    pricingRow = pricingRes.value.data.find((m) => m && m.model_name === model) || null;
  }

  let perfRow = null;
  if (perfRes.status === "fulfilled" && Array.isArray(perfRes.value?.data?.models)) {
    perfRow = perfRes.value.data.models.find((m) => m && m.model_name === model) || null;
  }

  if (!contract && !pricingRow && !perfRow) {
    if (contractRes.status === "rejected") {
      throw contractRes.reason;
    }
    throw new UsageError(`model not found: ${model}`, { param: "model" });
  }

  const health = summarizeHealth(perfRow);
  const out = {
    model_id: contract?.model_id || model,
    display_name: contract?.display_name || model,
    family: contract?.family || null,
    brand_name: contract?.brand_name || null,
    execution_status: contract?.execution_status || (pricingRow ? "listed" : null),
    status: contract?.status || null,
    groups: pricingRow?.enable_groups || [],
    billing: contract?.billing || (pricingRow
      ? {
          quota_type: pricingRow.quota_type ?? null,
          model_price: pricingRow.model_price ?? null,
          model_ratio: pricingRow.model_ratio ?? null,
        }
      : null),
    health,
    operations: contract?.operations || [],
    endpoints: contract?.endpoints || [],
    service_notes: contract?.service_notes || null,
    unknowns: contract?.unknowns || [],
    examples: suggestExamples(model, contract),
  };
  ctx.out.ok(out);
}

module.exports = { run, parseInspectArgs };
