const { UsageError } = require("../../lib/output");

function takeFlagValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`missing value for ${flagName}`);
  }
  return args[idx + 1];
}

function sliceFlagValue(arg) {
  return arg.slice(arg.indexOf("=") + 1);
}

function parseHostedFlags(args) {
  const flags = { files: [], channelIds: [] };
  const positional = [];
  for (let i = 0; i < args.length; i++) {
    const a = args[i];
    if (a === "--channel") {
      flags.channel = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--channel=")) {
      flags.channel = sliceFlagValue(a);
    } else if (a === "--channels") {
      flags.channels = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--channels=")) {
      flags.channels = sliceFlagValue(a);
    } else if (a === "--sku") {
      flags.sku = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--sku=")) {
      flags.sku = sliceFlagValue(a);
    } else if (a === "--quantity" || a === "-n") {
      flags.quantity = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--quantity=")) {
      flags.quantity = sliceFlagValue(a);
    } else if (a === "--status") {
      flags.status = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--status=")) {
      flags.status = sliceFlagValue(a);
    } else if (a === "--nickname" || a === "--nick-name") {
      flags.nickname = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--nickname=") || a.startsWith("--nick-name=")) {
      flags.nickname = sliceFlagValue(a);
    } else if (a === "--avatar" || a === "--avatar-url") {
      flags.avatar = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--avatar=") || a.startsWith("--avatar-url=")) {
      flags.avatar = sliceFlagValue(a);
    } else if (a === "--bio") {
      flags.bio = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--bio=")) {
      flags.bio = sliceFlagValue(a);
    } else if (a === "--site") {
      flags.site = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--site=")) {
      flags.site = sliceFlagValue(a);
    } else if (a === "--keywords") {
      flags.keywords = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--keywords=")) {
      flags.keywords = sliceFlagValue(a);
    } else if (a === "--media" || a === "--media-url") {
      flags.media = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--media=") || a.startsWith("--media-url=")) {
      flags.media = sliceFlagValue(a);
    } else if (a === "--file") {
      flags.files.push(takeFlagValue(args, i, a));
      i++;
    } else if (a.startsWith("--file=")) {
      flags.files.push(sliceFlagValue(a));
    } else if (a === "--caption" || a === "--text") {
      flags.caption = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--caption=") || a.startsWith("--text=")) {
      flags.caption = sliceFlagValue(a);
    } else if (a === "--scheduled-for" || a === "--schedule") {
      flags.scheduledFor = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--scheduled-for=") || a.startsWith("--schedule=")) {
      flags.scheduledFor = sliceFlagValue(a);
    } else if (a === "--idempotency-key") {
      flags.idempotencyKey = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--idempotency-key=")) {
      flags.idempotencyKey = sliceFlagValue(a);
    } else if (a === "--content-type") {
      flags.contentType = takeFlagValue(args, i, a);
      i++;
    } else if (a.startsWith("--content-type=")) {
      flags.contentType = sliceFlagValue(a);
    } else if (a === "--confirm") {
      flags.confirm = true;
    } else if (a.startsWith("--")) {
      throw new UsageError(`unknown hosted flag: ${a}`);
    } else {
      positional.push(a);
    }
  }
  return { flags, positional };
}

function parseChannelIds(raw) {
  if (!raw) return [];
  return String(raw)
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => {
      const n = Number(s);
      if (!Number.isInteger(n) || n <= 0) {
        throw new UsageError(`invalid channel id: ${s}`);
      }
      return n;
    });
}

function parseKeywords(raw) {
  if (!raw) return undefined;
  return String(raw)
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}

function parseScheduledAt(raw) {
  if (!raw) return 0;
  const num = Number(raw);
  if (!Number.isNaN(num) && num > 0) {
    return Math.floor(num > 1e11 ? num / 1000 : num);
  }
  const ms = Date.parse(raw);
  if (Number.isNaN(ms) || ms <= 0) {
    throw new UsageError(`invalid scheduled-for time: ${raw}`);
  }
  return Math.floor(ms / 1000);
}

module.exports = {
  parseHostedFlags,
  parseChannelIds,
  parseKeywords,
  parseScheduledAt,
};
