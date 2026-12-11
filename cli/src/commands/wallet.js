/**
 * omnimux wallet — workspace billing, top-up methods, history, subscriptions,
 * redemption codes, and hosted checkout link generation.
 *
 * Never auto-completes real-money payment in terminal without user browser action.
 */

const { ApiError, AuthError, UsageError } = require("../lib/errors");
const { openUrl } = require("../lib/open-url");

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseHistoryFlags(args, globalFlags = {}) {
  const opts = {
    page: 1,
    pageSize: globalFlags.pageSize ? Number(globalFlags.pageSize) : 20,
    keyword: "",
  };
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--page") {
      opts.page = Number(takeValue(args, i, a));
      i++;
    } else if (a.startsWith("--page=")) {
      opts.page = Number(a.slice("--page=".length));
    } else if (a === "--page-size") {
      opts.pageSize = Number(takeValue(args, i, a));
      i++;
    } else if (a.startsWith("--page-size=")) {
      opts.pageSize = Number(a.slice("--page-size=".length));
    } else if (a === "--keyword" || a === "-k") {
      opts.keyword = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--keyword=")) {
      opts.keyword = a.slice("--keyword=".length).trim();
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for wallet history: ${a}`, { param: a });
    }
  }
  if (!Number.isInteger(opts.page) || opts.page < 1) {
    throw new UsageError("--page must be a positive integer", { param: "--page" });
  }
  if (!Number.isInteger(opts.pageSize) || opts.pageSize < 1 || opts.pageSize > 100) {
    throw new UsageError("--page-size must be between 1 and 100", { param: "--page-size" });
  }
  return opts;
}

function parseTopupFlags(args, globalFlags = {}) {
  const opts = {
    amount: undefined,
    method: "",
    productId: "",
    noOpen: Boolean(globalFlags.noOpen),
    dryRun: Boolean(globalFlags.dryRun),
  };
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--amount" || a === "-a") {
      opts.amount = Number(takeValue(args, i, a));
      i++;
    } else if (a.startsWith("--amount=")) {
      opts.amount = Number(a.slice("--amount=".length));
    } else if (a === "--method") {
      opts.method = String(takeValue(args, i, a)).trim().toLowerCase();
      i++;
    } else if (a.startsWith("--method=")) {
      opts.method = a.slice("--method=".length).trim().toLowerCase();
    } else if (a === "--product-id") {
      opts.productId = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--product-id=")) {
      opts.productId = a.slice("--product-id=".length).trim();
    } else if (a === "--no-open") {
      opts.noOpen = true;
    } else if (a === "--dry-run") {
      opts.dryRun = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for wallet topup: ${a}`, { param: a });
    } else if (opts.amount === undefined && /^\d+$/.test(a)) {
      opts.amount = Number(a);
    }
  }
  if (opts.method === "creem") {
    if (!opts.productId) {
      throw new UsageError("--product-id is required when --method=creem", { param: "--product-id" });
    }
  } else {
    if (!Number.isInteger(opts.amount) || opts.amount < 1 || opts.amount > 10000) {
      throw new UsageError("--amount must be an integer between 1 and 10000", { param: "--amount" });
    }
  }
  return opts;
}

async function info(ctx) {
  const res = await ctx.api("GET", "/api/user/topup/info");
  ctx.out.ok(res?.data || res);
}

async function history(ctx) {
  const opts = parseHistoryFlags(ctx.args, ctx.flags);
  const qs = new URLSearchParams({
    p: String(opts.page),
    page_size: String(opts.pageSize),
  });
  if (opts.keyword) qs.set("keyword", opts.keyword);
  const res = await ctx.api("GET", `/api/user/topup/self?${qs.toString()}`);
  ctx.out.ok(res?.data || res);
}

async function subscriptions(ctx) {
  const res = await ctx.api("GET", "/api/subscription/self");
  ctx.out.ok(res?.data || res);
}

async function plans(ctx) {
  const res = await ctx.api("GET", "/api/subscription/plans");
  ctx.out.ok(res?.data || res);
}

async function redeem(ctx) {
  let dryRun = Boolean(ctx.dryRun || ctx.flags.dryRun);
  let code = "";
  for (const raw of ctx.args) {
    if (raw === "--dry-run") dryRun = true;
    else if (String(raw).startsWith("-")) throw new UsageError(`unknown flag for wallet redeem: ${raw}`, { param: raw });
    else if (!code) code = String(raw).trim();
  }
  if (!code) {
    throw new UsageError("usage: omnimux wallet redeem <code> [--dry-run]", { param: "code" });
  }
  if (dryRun) {
    ctx.out.ok({
      dry_run: true,
      endpoint: "/api/user/topup",
      code_length: code.length,
      cost_usd: 0,
    });
    return;
  }
  let res;
  try {
    res = await ctx.api("POST", "/api/user/topup", { key: code });
  } catch (err) {
    if (err && err.subtype === "scope_required") {
      throw new AuthError("access token lacks wallet:write scope required to redeem vouchers", {
        subtype: "scope_required",
        hint: "browser device login grants read-only wallet:read; use a Personal Access Token with wallet:write granted in the console",
      });
    }
    throw err;
  }
  ctx.out.ok({
    redeemed: true,
    credited_quota: res?.data ?? null,
  });
}

function chooseEnabledMethod(infoData, preferred) {
  if (preferred) {
    if (["stripe", "waffo_pancake", "waffo", "creem"].includes(preferred)) {
      return preferred;
    }
    throw new UsageError("--method must be stripe, waffo_pancake, waffo, or creem", { param: "--method" });
  }
  if (infoData?.enable_stripe_topup) return "stripe";
  if (infoData?.enable_waffo_pancake_topup) return "waffo_pancake";
  if (infoData?.enable_waffo_topup) return "waffo";
  if (infoData?.enable_creem_topup) return "creem";
  throw new UsageError("no hosted top-up payment method is currently enabled");
}

function extractCheckoutUrl(data) {
  if (!data || typeof data !== "object") return null;
  return data.checkout_url || data.pay_link || data.payment_url || data.url || null;
}

async function topup(ctx) {
  const opts = parseTopupFlags(ctx.args, ctx.flags);

  if (ctx.dryRun || opts.dryRun) {
    const method = opts.method || "auto";
    ctx.out.ok({
      dry_run: true,
      method,
      ...(opts.amount !== undefined ? { amount: opts.amount } : {}),
      ...(opts.productId ? { product_id: opts.productId } : {}),
      would: "create hosted checkout URL (user completes payment in browser)",
      cost_usd: 0,
    });
    return;
  }

  const infoRes = await ctx.api("GET", "/api/user/topup/info");
  const infoData = infoRes?.data || {};
  const method = chooseEnabledMethod(infoData, opts.method);

  let endpoint = "";
  let body = {};
  if (method === "stripe") {
    endpoint = "/api/user/stripe/pay";
    body = { amount: opts.amount, payment_method: "stripe" };
  } else if (method === "waffo_pancake") {
    endpoint = "/api/user/waffo-pancake/pay";
    body = { amount: opts.amount };
  } else if (method === "waffo") {
    endpoint = "/api/user/waffo/pay";
    body = { amount: opts.amount };
  } else if (method === "creem") {
    endpoint = "/api/user/creem/pay";
    body = { product_id: opts.productId, payment_method: "creem" };
  }

  let payRes;
  try {
    payRes = await ctx.api("POST", endpoint, body);
  } catch (err) {
    if (err && err.subtype === "scope_required") {
      throw new AuthError("access token lacks wallet:write scope required to create top-up orders", {
        subtype: "scope_required",
        hint: "browser device login grants read-only wallet:read; use a Personal Access Token with wallet:write granted in the console",
      });
    }
    throw err;
  }
  if (payRes && payRes.message === "error") {
    const errText = typeof payRes.data === "string" && payRes.data ? payRes.data : "top-up payment request rejected";
    throw new ApiError(errText, { status: 400, subtype: "payment_rejected" });
  }
  const payload = payRes?.data || payRes || {};
  const checkoutUrl = extractCheckoutUrl(payload);
  if (!checkoutUrl) {
    throw new ApiError("top-up gateway did not return a checkout URL", { status: 502, subtype: "bad_gateway" });
  }
  let browserOpened = false;
  if (!opts.noOpen) {
    browserOpened = Boolean(openUrl(checkoutUrl)?.ok);
  }

  ctx.out.ok({
    method,
    ...(opts.amount !== undefined ? { amount: opts.amount } : {}),
    ...(opts.productId ? { product_id: opts.productId } : {}),
    checkout_url: checkoutUrl,
    ...(payload.order_id ? { order_id: payload.order_id } : {}),
    browser_opened: browserOpened,
  });
}

const SUBCOMMANDS = {
  info,
  history,
  subscriptions,
  plans,
  redeem,
  topup,
};

async function run(ctx) {
  const sub = ctx.args[0];
  if (!sub || sub === "info") {
    await info({ ...ctx, args: sub === "info" ? ctx.args.slice(1) : ctx.args });
    return;
  }
  const handler = SUBCOMMANDS[sub];
  if (!handler) {
    throw new UsageError(`unknown wallet subcommand: ${sub} (expected: info, history, subscriptions, plans, redeem, topup)`);
  }
  await handler({ ...ctx, args: ctx.args.slice(1) });
}

module.exports = { run, parseTopupFlags, parseHistoryFlags, chooseEnabledMethod };
