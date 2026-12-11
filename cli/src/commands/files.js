/**
 * omnimux files — gateway file storage & quota management.
 *
 *   omnimux files quota
 *   omnimux files upload <local_path> [--path=photos] [--dry-run]
 *   omnimux files upload-url <remote_url> [--path=photos] [--file-name=...] [--dry-run]
 */

const fs = require("fs");
const path = require("path");
const { UsageError } = require("../lib/errors");
const { uploadGatewayFile } = require("../lib/upload");

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseUploadFlags(args, globalFlags = {}) {
  const opts = {
    target: "",
    uploadPath: "photos",
    fileName: "",
    dryRun: Boolean(globalFlags.dryRun),
  };
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--path") {
      opts.uploadPath = String(takeValue(args, i, "--path")).trim();
      i++;
    } else if (a.startsWith("--path=")) {
      opts.uploadPath = a.slice("--path=".length).trim();
    } else if (a === "--file-name") {
      opts.fileName = String(takeValue(args, i, "--file-name")).trim();
      i++;
    } else if (a.startsWith("--file-name=")) {
      opts.fileName = a.slice("--file-name=".length).trim();
    } else if (a === "--dry-run") {
      opts.dryRun = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for files: ${a}`, { param: a });
    } else if (!opts.target) {
      opts.target = a.trim();
    }
  }
  if (!opts.uploadPath) opts.uploadPath = "photos";
  return opts;
}

async function quota(ctx) {
  const res = await ctx.api("GET", "/api/v1/files/quota");
  ctx.out.ok(res?.data || res);
}

async function upload(ctx) {
  const opts = parseUploadFlags(ctx.args, ctx.flags);
  if (!opts.target) {
    throw new UsageError("usage: omnimux files upload <local_path> [--path=photos] [--dry-run]", { param: "path" });
  }
  const absPath = path.resolve(opts.target);
  if (!fs.existsSync(absPath)) {
    throw new UsageError(`file not found: ${opts.target}`, { param: "path" });
  }
  const st = fs.statSync(absPath);
  if (!st.isFile()) {
    throw new UsageError(`not a regular file: ${opts.target}`, { param: "path" });
  }

  if (ctx.dryRun || opts.dryRun) {
    ctx.out.ok({
      dry_run: true,
      endpoint: "/api/v1/files/upload/stream",
      file_name: path.basename(absPath),
      file_size: st.size,
      upload_path: opts.uploadPath,
      cost_usd: 0,
    });
    return;
  }

  const uploaded = await uploadGatewayFile(ctx.auth, absPath, opts.uploadPath);
  ctx.out.ok(uploaded);
}

async function uploadUrl(ctx) {
  const opts = parseUploadFlags(ctx.args, ctx.flags);
  if (!opts.target) {
    throw new UsageError("usage: omnimux files upload-url <remote_url> [--path=photos] [--file-name=...] [--dry-run]", { param: "url" });
  }
  let parsed;
  try {
    parsed = new URL(opts.target);
  } catch {
    throw new UsageError("url must be a valid http or https URL", { param: "url" });
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new UsageError("url must start with http:// or https://", { param: "url" });
  }

  const body = {
    file_url: opts.target,
    upload_path: opts.uploadPath,
    ...(opts.fileName ? { file_name: opts.fileName } : {}),
  };

  if (ctx.dryRun || opts.dryRun) {
    ctx.out.ok({
      dry_run: true,
      endpoint: "/api/v1/files/upload/url",
      body,
      cost_usd: 0,
    });
    return;
  }

  const res = await ctx.api("POST", "/api/v1/files/upload/url", body, null, { timeoutMs: 60000 });
  ctx.out.ok(res?.data || res);
}

const SUBCOMMANDS = {
  quota,
  upload,
  "upload-url": uploadUrl,
};

async function run(ctx) {
  const sub = ctx.args[0];
  if (!sub || sub === "quota") {
    await quota({ ...ctx, args: sub === "quota" ? ctx.args.slice(1) : ctx.args });
    return;
  }
  const handler = SUBCOMMANDS[sub];
  if (!handler) {
    throw new UsageError(`unknown files subcommand: ${sub} (expected: quota, upload, upload-url)`);
  }
  await handler({ ...ctx, args: ctx.args.slice(1) });
}

module.exports = { run, parseUploadFlags };
