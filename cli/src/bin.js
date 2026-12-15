#!/usr/bin/env node
/**
 * omnimux CLI entry point.
 *
 * Pure JavaScript (CommonJS), zero runtime dependencies.
 * Runs on Node >= 18 and Bun (native fetch).
 *
 * Agent RPC: success envelope on stdout, error envelope on stderr.
 * See cli/docs/ERROR_CONTRACT.md.
 */

const {
  requireBaseUrl,
  requireUserId,
  isBlank,
} = require("./lib/config");
const { resolveAccessToken } = require("./lib/secrets");
const { apiRequest } = require("./lib/http");
const {
  printError,
  createOut,
  setActiveMeta,
  ok,
} = require("./lib/output");
const { UsageError, AuthError } = require("./lib/errors");
const { sanitize } = require("./lib/mask");
const { maybeAutoUpdate } = require("./lib/update");
const { enforceRiskGate } = require("./lib/risk");
const { composeNotices } = require("./lib/notices");

const PKG = require("../package.json");

// --- Argument parsing ---

function parseArgs(argv) {
  const flags = {
    pretty: false,
    baseUrl: undefined,
    help: false,
    version: false,
    noOpen: false,
    noWait: false,
    check: false,
    force: false,
    noAutoUpdate: false,
    dryRun: false,
    yes: false,
    verify: false,
    printConfig: false,
    readOnly: false,
    withSkills: false,
    noSkills: false,
    offline: false,
  };
  const args = [];
  let i = 0;
  let afterDashDash = false;
  while (i < argv.length) {
    const arg = argv[i];
    if (afterDashDash) {
      args.push(arg);
      i++;
      continue;
    }
    if (arg === "--") {
      afterDashDash = true;
      i++;
      continue;
    }
    if (arg === "--pretty") {
      flags.pretty = true;
    } else if (arg === "--no-open") {
      flags.noOpen = true;
    } else if (arg === "--no-wait") {
      flags.noWait = true;
    } else if (arg === "--check") {
      flags.check = true;
    } else if (arg === "--force") {
      flags.force = true;
    } else if (arg === "--no-auto-update") {
      flags.noAutoUpdate = true;
    } else if (arg === "--dry-run") {
      flags.dryRun = true;
    } else if (arg === "--yes") {
      flags.yes = true;
    } else if (arg === "--verify") {
      flags.verify = true;
    } else if (arg === "--print-config") {
      flags.printConfig = true;
    } else if (arg === "--read-only") {
      flags.readOnly = true;
    } else if (arg === "--with-skills") {
      flags.withSkills = true;
      flags.noSkills = false;
    } else if (arg === "--no-skills") {
      flags.noSkills = true;
      flags.withSkills = false;
    } else if (arg === "--user") {
      flags.user = true;
    } else if (arg === "--project") {
      flags.project = true;
    } else if (arg === "--mode") {
      flags.modeProvided = true;
      if (i + 1 < argv.length && !String(argv[i + 1]).startsWith("-")) {
        flags.mode = argv[++i];
      } else {
        flags.mode = "";
      }
    } else if (arg.startsWith("--mode=")) {
      flags.modeProvided = true;
      flags.mode = arg.slice("--mode=".length);
    } else if (arg === "--resume") {
      flags.resume = argv[++i];
    } else if (arg.startsWith("--resume=")) {
      flags.resume = arg.slice("--resume=".length);
    } else if (arg === "--help" || arg === "-h") {
      flags.help = true;
    } else if (arg === "--version" || arg === "-v") {
      flags.version = true;
    } else if (arg === "--base-url") {
      flags.baseUrl = argv[++i];
    } else if (arg.startsWith("--base-url=")) {
      flags.baseUrl = arg.slice("--base-url=".length);
    } else if (arg.startsWith("--group=")) {
      flags.group = arg.slice("--group=".length);
    } else if (arg === "--group") {
      flags.group = argv[++i];
    } else if (arg.startsWith("--quota=")) {
      flags.quota = arg.slice("--quota=".length);
    } else if (arg === "--quota") {
      flags.quota = argv[++i];
    } else if (arg.startsWith("--page-size=")) {
      flags.pageSize = arg.slice("--page-size=".length);
    } else if (arg.startsWith("--timeout=")) {
      flags.timeout = arg.slice("--timeout=".length);
    } else if (arg === "--timeout") {
      flags.timeout = argv[++i];
    } else if (arg.startsWith("--query=")) {
      flags.query = arg.slice("--query=".length);
    } else if (arg === "--query" || arg === "-q") {
      flags.query = argv[++i];
    } else if (arg.startsWith("--scene=")) {
      flags.scene = arg.slice("--scene=".length);
    } else if (arg === "--scene") {
      flags.scene = argv[++i];
    } else if (arg.startsWith("--category=")) {
      flags.category = arg.slice("--category=".length);
    } else if (arg === "--category") {
      flags.category = argv[++i];
    } else if (arg.startsWith("--language=")) {
      flags.language = arg.slice("--language=".length);
    } else if (arg === "--language" || arg === "--lang") {
      flags.language = argv[++i];
    } else if (arg.startsWith("--lang=")) {
      flags.language = arg.slice("--lang=".length);
    } else if (arg.startsWith("--model=")) {
      flags.model = arg.slice("--model=".length);
    } else if (arg === "--model" || arg === "-m") {
      flags.model = argv[++i];
    } else if (arg.startsWith("--limit=")) {
      flags.limit = arg.slice("--limit=".length);
    } else if (arg === "--limit") {
      flags.limit = argv[++i];
    } else if (arg === "--include-unavailable") {
      flags.includeUnavailable = true;
    } else if (arg === "--cli-only") {
      flags.cliOnly = true;
    } else if (arg === "--models-only") {
      flags.modelsOnly = true;
    } else if (arg === "--with-links-summary") {
      flags.withLinksSummary = true;
    } else if (arg === "--with-images-summary") {
      flags.withImagesSummary = true;
    } else if (arg === "--with-generated-alt") {
      flags.withGeneratedAlt = true;
    } else if (arg === "--no-cache") {
      flags.noCache = true;
    } else if (arg === "--offline") {
      flags.offline = true;
    } else if (arg === "--identity-lock" || arg === "--no-identity-lock" || arg === "--overwrite") {
      args.push(arg);
    } else if (arg.startsWith("--")) {
      // Pass through unknown flags for subcommands (e.g. social connect --platform tiktok).
      args.push(arg);
      if (!arg.includes("=") && i + 1 < argv.length && !String(argv[i + 1]).startsWith("-")) {
        args.push(argv[++i]);
      }
    } else {
      args.push(arg);
    }
    i++;
  }
  return { flags, args };
}

// auth: "none"  — no base_url or token needed
// auth: "base"  — base_url needed, token optional
// auth: "full"  — base_url + access token + user id required
// Static requires so `bun build --compile` embeds every command module.
const COMMANDS = {
  discover: { run: require("./commands/discover").run, auth: "base" },
  inspect: { run: require("./commands/inspect").run, auth: "base" },
  doctor: { run: require("./commands/doctor").run, auth: "none" },
  read: { run: require("./commands/read").run, auth: "full" },
  run: { run: require("./commands/run").run, auth: "full" },
  files: { run: require("./commands/files").run, auth: "full" },
  runs: { run: require("./commands/runs").run, auth: "full" },
  whoami: { run: require("./commands/whoami").run, auth: "full" },
  wallet: { run: require("./commands/wallet").run, auth: "full" },
  models: { run: require("./commands/models").run, auth: "full" },
  pricing: { run: require("./commands/pricing").run, auth: "base" },
  assets: { run: require("./commands/assets").run, auth: "base" },
  groups: { run: require("./commands/groups").run, auth: "full" },
  balance: { run: require("./commands/balance").run, auth: "full" },
  tokens: { run: require("./commands/tokens").run, auth: "full" },
  voices: { run: require("./commands/voices").run, auth: "none" },
  login: { run: require("./commands/login").run, auth: "base" },
  logout: { run: require("./commands/logout").run, auth: "none" },
  config: { run: require("./commands/config").run, auth: "none" },
  "scan-config": { run: require("./commands/scan-config").run, auth: "none" },
  update: { run: require("./commands/update").run, auth: "none" },
  upgrade: { run: require("./commands/update").run, auth: "none" },
  skill: { run: require("./commands/skill").run, auth: "none" },
  social: { run: require("./commands/social").run, auth: "full" },
  hosted: { run: require("./commands/hosted").run, auth: "full" },
  influencer: { run: require("./commands/influencer").run, auth: "full" },
  inspiration: { run: require("./commands/inspiration").run, auth: "full" },
  research: { run: require("./commands/research").run, auth: "full" },
  mcp: { run: require("./commands/mcp").run, auth: "none" },
  setup: { run: require("./commands/setup").run, auth: "none" },
  schema: { run: require("./commands/schema").run, auth: "none" },
  help: { run: require("./commands/help").run, auth: "none" },
};

function buildAuth(flags, level) {
  if (level === "none") return { baseUrl: "", accessToken: "", userId: "" };
  const { value: baseUrl } = requireBaseUrl(flags.baseUrl);
  if (level === "base") return { baseUrl, accessToken: "", userId: "" };
  const { value: accessToken } = resolveAccessToken();
  if (isBlank(accessToken)) {
    throw new AuthError("access token is not configured", {
      subtype: "token_missing",
      hint: "sign in or set a token, then retry",
      recovery: { command: "omnimux", args: ["login", "--no-wait"] },
    });
  }
  const { value: userId } = requireUserId();
  return { baseUrl, accessToken, userId };
}

/**
 * Resolve leaf name for meta.command (best-effort).
 */
function resolveCommandMetaName(commandName, args) {
  if (commandName === "assets") {
    const action = require("./commands/assets").ACTIONS.includes(args[0]) ? args[0] : "catalog";
    return `assets.${action}`;
  }
  if (commandName === "influencer") {
    if (args[0] === "options" || args[0] === "taxonomy") return `influencer.${args[0]}`;
    return [commandName, args[0], args[1]].filter(Boolean).join(".");
  }
  if (commandName === "login" && args[0] === "status") return "login.status";
  if (commandName === "tokens" && args[0]) {
    const sub = args[0];
    if (["create", "switch-group", "copy", "apply", "exec"].includes(sub)) {
      return `tokens.${sub}`;
    }
  }
  if (commandName === "skill") {
    const sub = String(args[0] || "status").toLowerCase();
    if (sub === "read") return "skill.read";
    if (sub === "install") return "skill.install";
    if (sub === "update" || sub === "sync") return "skill.update";
    if (sub === "uninstall" || sub === "remove") return "skill.uninstall";
    if (sub === "status" || sub === "list") return "skill.status";
    return "skill";
  }
  if (commandName === "inspiration") {
    const sub = String(args[0] || "").toLowerCase();
    if (!sub || sub === "help") return "inspiration";
    if (["status", "categories", "public", "get", "list", "item", "tags", "publish", "share"].includes(sub)) {
      return `inspiration.${sub}`;
    }
  }
  if (commandName === "social" && args[0]) {
    const sub = String(args[0]).toLowerCase();
    if (sub === "media" && String(args[1] || "").toLowerCase() === "upload") {
      return "social.media.upload";
    }
    if (["status", "seats", "accounts", "connect", "disconnect", "creator-info", "post", "post-status"].includes(sub)) {
      return `social.${sub}`;
    }
  }
  if (commandName === "research" && args[0]) {
    const sub = args[0];
    if (["transcript", "search", "channel", "comments", "video"].includes(sub)) {
      return `research.${sub}`;
    }
  }
  if (commandName === "files") {
    const sub = args[0] && ["quota", "upload", "upload-url"].includes(args[0]) ? args[0] : "quota";
    return `files.${sub}`;
  }
  if (commandName === "runs") {
    const sub = args[0] && ["list", "get", "artifacts", "usage"].includes(args[0]) ? args[0] : "list";
    return `runs.${sub}`;
  }
  if (commandName === "wallet") {
    const sub = args[0] && ["info", "history", "subscriptions", "plans", "redeem", "topup"].includes(args[0]) ? args[0] : "info";
    return `wallet.${sub}`;
  }
  if (commandName === "hosted" && args[0]) {
    const sub = args[0];
    if (
      [
        "status",
        "skus",
        "channels",
        "channel",
        "brand",
        "post",
        "batch",
        "tasks",
        "task",
        "cancel",
        "upload",
        "buy",
        "addon",
        "renew",
        "order",
      ].includes(sub)
    ) {
      return `hosted.${sub}`;
    }
  }
  if (commandName === "mcp" && args[0]) {
    if (["serve", "tools", "remote"].includes(args[0])) return `mcp.${args[0]}`;
  }
  if (commandName === "setup") {
    if (args[0] === "check" || args[0] === "status") return "setup.check";
    return "setup";
  }
  return commandName;
}

async function main() {
  const { flags, args } = parseArgs(process.argv.slice(2));

  if (flags.version) {
    setActiveMeta({ command: "version", cli_version: PKG.version });
    ok({ version: PKG.version }, { pretty: flags.pretty });
    return;
  }

  let commandName = args[0];
  let cmdArgs = args.slice(1);

  if (!commandName || flags.help || commandName === "help") {
    commandName = "help";
    cmdArgs = args[0] === "help" ? args.slice(1) : [];
  }

  const command = COMMANDS[commandName];
  if (!command) {
    setActiveMeta({ command: commandName || "unknown", cli_version: PKG.version });
    throw new UsageError(`unknown command: ${commandName} (run \`omnimux help\`)`, {
      subtype: "unknown_command",
      recovery: { command: "omnimux", args: ["help"] },
    });
  }

  const metaCommand = resolveCommandMetaName(commandName, cmdArgs);
  setActiveMeta({ command: metaCommand, cli_version: PKG.version });

  // Risk gate before auto-update / secrets / network (fail closed).
  const risk = enforceRiskGate(metaCommand, flags, process.argv.slice(2));

  // Resolve auth requirement per leaf when available; fall back to command default.
  let authLevel = (risk.leaf && risk.leaf.auth) || command.auth;
  if (commandName === "login" && cmdArgs[0] === "status") {
    authLevel = "none";
  }
  if (commandName === "inspiration" && (!cmdArgs[0] || String(cmdArgs[0]).toLowerCase() === "help")) {
    authLevel = "none";
  }
  // Dry-run previews that need no API: skip credential requirements.
  if (risk.dryRun && risk.leaf && risk.leaf.dryRun && risk.leaf.dryRunMode !== "server") {
    authLevel = "none";
  }

  const isMcpServe = commandName === "mcp" && cmdArgs[0] === "serve";

  // Background self-update is a side effect — never under --dry-run or mcp serve.
  let autoUpdateResult = null;
  if (!flags.dryRun && !isMcpServe) {
    autoUpdateResult = await maybeAutoUpdate({
      currentVersion: PKG.version,
      flags,
      commandName,
      onUpdated: (result) => {
        void result;
      },
    });
  }

  // Agent recovery notices on success envelopes (suppressible via env).
  const notices = isMcpServe
    ? undefined
    : composeNotices({
        cliVersion: PKG.version,
        autoUpdateResult,
        cwd: process.cwd(),
      });
  setActiveMeta({
    command: metaCommand,
    cli_version: PKG.version,
    notices,
  });

  const auth = buildAuth(flags, authLevel);
  const out = createOut(flags);
  const ctx = {
    flags,
    args: cmdArgs,
    auth,
    out,
    dryRun: risk.dryRun,
    api: (method, urlPath, body, extraHeaders, requestOptions) =>
      apiRequest(auth, method, urlPath, body, extraHeaders, requestOptions),
  };
  await command.run(ctx);
}

if (require.main === module) {
  main().catch((err) => {
    process.exitCode = printError(err instanceof Error ? err : new Error(sanitize(String(err))));
  });
}

// Exported for unit tests (not a public CLI API).
module.exports = { parseArgs, COMMANDS, buildAuth };
