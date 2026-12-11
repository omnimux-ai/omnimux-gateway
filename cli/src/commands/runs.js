/**
 * omnimux runs — inspect async gateway tasks, artifacts, and personal usage logs.
 *
 *   omnimux runs list [--platform=...] [--status=...] [--action=...] [--page=1] [--page-size=20]
 *   omnimux runs get <task_id> [--token-id=...] [-w/--wait [sec]] [-o/--output <file>]
 *   omnimux runs artifacts <task_id> [--token-id=...]
 *   omnimux runs usage [--model=...] [--page=1] [--page-size=20]
 */

const fs = require("fs");
const path = require("path");
const { UsageError } = require("../lib/errors");
const { relayRequest } = require("../lib/relay");
const { sanitizeDeep } = require("../lib/output");
const { QUOTA_PER_USD } = require("./balance");
const { isTerminalTaskStatus } = require("./run");

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseListFlags(args, globalFlags = {}) {
  const opts = {
    platform: "",
    status: "",
    action: "",
    model: globalFlags.model ? String(globalFlags.model).trim() : "",
    page: 1,
    pageSize: globalFlags.pageSize ? Number(globalFlags.pageSize) : 20,
  };
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--platform") {
      opts.platform = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--platform=")) {
      opts.platform = a.slice("--platform=".length).trim();
    } else if (a === "--status") {
      opts.status = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--status=")) {
      opts.status = a.slice("--status=".length).trim();
    } else if (a === "--action") {
      opts.action = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--action=")) {
      opts.action = a.slice("--action=".length).trim();
    } else if (a === "--model" || a === "-m") {
      opts.model = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--model=")) {
      opts.model = a.slice("--model=".length).trim();
    } else if (a === "--page") {
      opts.page = Number(takeValue(args, i, a));
      i++;
    } else if (a.startsWith("--page=")) {
      opts.page = Number(a.slice("--page=".length));
    } else if (a === "--page-size") {
      opts.pageSize = Number(takeValue(args, i, a));
      i++;
    } else if (a.startsWith("--page-size=")) {
      opts.pageSize = Number(a.slice("--page-size=".length));
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for runs: ${a}`, { param: a });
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

function parseTaskTargetFlags(args) {
  const opts = {
    taskId: "",
    tokenId: undefined,
    wait: false,
    waitSec: 120,
    output: undefined,
  };
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--task-id" || a === "-r") {
      opts.taskId = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--task-id=")) {
      opts.taskId = a.slice("--task-id=".length).trim();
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
    } else if (a === "--wait" || a === "-w") {
      opts.wait = true;
      const next = i + 1 < args.length ? String(args[i + 1]) : "";
      const hasRemainingPositional = i + 2 < args.length && !String(args[i + 2]).startsWith("-");
      if (/^[1-9]\d{0,2}$/.test(next) && Number(next) <= 600 && (opts.taskId || hasRemainingPositional)) {
        opts.waitSec = Number(args[++i]);
      }
    } else if (a.startsWith("--wait=")) {
      opts.wait = true;
      opts.waitSec = Number(a.slice("--wait=".length));
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag: ${a}`, { param: a });
    } else if (!opts.taskId) {
      opts.taskId = a.trim();
    }
  }
  if (!opts.taskId) {
    throw new UsageError("task_id is required", { param: "task_id" });
  }
  if (opts.wait && (!Number.isInteger(opts.waitSec) || opts.waitSec < 1 || opts.waitSec > 600)) {
    throw new UsageError("--wait timeout must be an integer between 1 and 600 seconds", { param: "--wait" });
  }
  return opts;
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function listRuns(ctx) {
  const opts = parseListFlags(ctx.args, ctx.flags);
  const qs = new URLSearchParams({
    p: String(opts.page),
    page_size: String(opts.pageSize),
  });
  if (opts.platform) qs.set("platform", opts.platform);
  if (opts.status) qs.set("status", opts.status);
  if (opts.action) qs.set("action", opts.action);
  const res = await ctx.api("GET", `/api/task/self?${qs.toString()}`);
  ctx.out.ok(res?.data || res);
}

async function getRun(ctx) {
  const opts = parseTaskTargetFlags(ctx.args);
  if (opts.output) {
    const parent = path.dirname(path.resolve(opts.output));
    if (!fs.existsSync(parent)) {
      throw new UsageError(`output parent directory does not exist: ${parent}`, { param: "--output" });
    }
  }

  const deadline = Date.now() + opts.waitSec * 1000;
  let delayMs = 2000;
  let latest = null;
  let timedOut = false;

  while (true) {
    const res = await relayRequest(ctx, "GET", `/v1/tasks/${encodeURIComponent(opts.taskId)}`, null, {
      tokenId: opts.tokenId,
      timeoutMs: 30000,
    });
    latest = res.json;
    const status = String(latest?.status || latest?.data?.status || "").toUpperCase();
    if (!opts.wait || isTerminalTaskStatus(status)) {
      break;
    }
    if (Date.now() >= deadline) {
      timedOut = true;
      break;
    }
    await sleep(Math.min(delayMs, Math.max(500, deadline - Date.now())));
    delayMs = Math.min(5000, Math.round(delayMs * 1.5));
  }

  const out = {
    ...(latest && typeof latest === "object" ? latest : { raw: latest }),
    ...(opts.wait ? { timed_out: timedOut } : {}),
  };

  if (opts.output) {
    fs.writeFileSync(opts.output, JSON.stringify(sanitizeDeep(out), null, 2) + "\n", "utf8");
    out.saved_to = opts.output;
  }

  ctx.out.ok(out);
}

async function artifactsRun(ctx) {
  const opts = parseTaskTargetFlags(ctx.args);
  const res = await relayRequest(ctx, "GET", `/v1/tasks/${encodeURIComponent(opts.taskId)}/artifacts`, null, {
    tokenId: opts.tokenId,
    timeoutMs: 30000,
  });
  ctx.out.ok(res.json !== null ? res.json : { raw: res.text });
}

async function usageRuns(ctx) {
  const opts = parseListFlags(ctx.args, ctx.flags);
  const logQs = new URLSearchParams({
    p: String(opts.page),
    page_size: String(opts.pageSize),
  });
  const statQs = new URLSearchParams();
  if (opts.model) {
    logQs.set("model_name", opts.model);
    statQs.set("model_name", opts.model);
  }
  const [logsRes, statRes] = await Promise.all([
    ctx.api("GET", `/api/log/self?${logQs.toString()}`),
    ctx.api("GET", `/api/log/self/stat${statQs.toString() ? "?" + statQs.toString() : ""}`),
  ]);
  const statData = statRes?.data || {};
  const quota = typeof statData.quota === "number" ? statData.quota : null;
  ctx.out.ok({
    stats: {
      ...statData,
      quota_usd: quota !== null ? Number((quota / QUOTA_PER_USD).toFixed(6)) : null,
    },
    logs: logsRes?.data || logsRes,
  });
}

const SUBCOMMANDS = {
  list: listRuns,
  get: getRun,
  artifacts: artifactsRun,
  usage: usageRuns,
};

async function run(ctx) {
  const sub = ctx.args[0];
  if (!sub || sub === "list") {
    await listRuns({ ...ctx, args: sub === "list" ? ctx.args.slice(1) : ctx.args });
    return;
  }
  const handler = SUBCOMMANDS[sub];
  if (!handler) {
    throw new UsageError(`unknown runs subcommand: ${sub} (expected: list, get, artifacts, usage)`);
  }
  await handler({ ...ctx, args: ctx.args.slice(1) });
}

module.exports = { run, parseListFlags, parseTaskTargetFlags };
