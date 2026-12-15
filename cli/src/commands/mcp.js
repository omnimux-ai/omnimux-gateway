/**
 * omnimux mcp — Stdio Model Context Protocol server, tool inventory, and remote /api/mcp helper.
 */

const { UsageError, ConfigError } = require("../lib/errors");
const { resolveBaseUrl } = require("../lib/config");
const { joinUrl } = require("../lib/http");
const {
  REMOTE_MCP_TOOLSETS,
  normalizeToolsets,
  buildRemoteMcpUrl,
  discoverRemoteMcp,
} = require("../lib/remote-mcp");
const {
  SUPPORTED_MCP_SURFACES,
  DEFAULT_MCP_SURFACE,
  DEFAULT_STDIO_MCP_TOOLSETS,
  STDIO_MCP_TOOLSETS,
  MCP_EXCLUDED_LEAVES,
  normalizeMcpSurface,
  normalizeStdioToolsets,
  listMcpTools,
} = require("../lib/mcp-tools");
const { startMcpServer } = require("../lib/mcp-server");

function parseMcpFlags(args, globalFlags = {}) {
  let readOnly = Boolean(globalFlags.readOnly);
  let surfaceRaw = globalFlags.surface;
  let toolsetsRaw = globalFlags.toolsets;
  const rest = [];
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--read-only") {
      readOnly = true;
    } else if (a === "--surface") {
      if (i + 1 >= args.length) {
        throw new UsageError("--surface requires a value", { param: "--surface" });
      }
      surfaceRaw = args[++i];
    } else if (a.startsWith("--surface=")) {
      surfaceRaw = a.slice("--surface=".length);
    } else if (a === "--toolsets") {
      if (i + 1 >= args.length) {
        throw new UsageError("--toolsets requires a value", { param: "--toolsets" });
      }
      toolsetsRaw = args[++i];
    } else if (a.startsWith("--toolsets=")) {
      toolsetsRaw = a.slice("--toolsets=".length);
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown mcp flag: ${a}`, { param: a });
    } else {
      rest.push(a);
    }
  }
  return {
    readOnly,
    surface: normalizeMcpSurface(surfaceRaw),
    toolsets: normalizeStdioToolsets(toolsetsRaw),
    rest,
  };
}

function parseMcpRemoteFlags(args, globalFlags = {}) {
  let check = Boolean(globalFlags.check);
  let toolsetsRaw = globalFlags.toolsets;
  const rest = [];
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--check") {
      check = true;
    } else if (a === "--toolsets") {
      if (i + 1 >= args.length) {
        throw new UsageError("--toolsets requires a value", { param: "--toolsets" });
      }
      toolsetsRaw = args[++i];
    } else if (a.startsWith("--toolsets=")) {
      toolsetsRaw = a.slice("--toolsets=".length);
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown mcp remote flag: ${a}`, { param: a });
    } else {
      rest.push(a);
    }
  }
  if (rest.length) {
    throw new UsageError(`unexpected mcp remote argument: ${rest[0]}`);
  }
  return {
    check,
    toolsets: normalizeToolsets(toolsetsRaw),
  };
}

async function run(ctx) {
  const [sub, ...rawRest] = ctx.args || [];
  const action = sub || "help";

  if (action === "serve") {
    const { readOnly, surface, toolsets, rest } = parseMcpFlags(rawRest, ctx.flags);
    if (rest.length) {
      throw new UsageError(`unexpected mcp serve argument: ${rest[0]}`);
    }
    await startMcpServer({
      readOnly,
      surface,
      toolsets,
      baseUrl: ctx.flags && ctx.flags.baseUrl ? String(ctx.flags.baseUrl) : "",
    });
    return;
  }

  if (action === "tools") {
    const { readOnly, surface, toolsets, rest } = parseMcpFlags(rawRest, ctx.flags);
    if (rest.length) {
      throw new UsageError(`unexpected mcp tools argument: ${rest[0]}`);
    }
    const tools = listMcpTools({ readOnly, surface, toolsets });
    const effectiveToolsets =
      toolsets.length > 0
        ? toolsets
        : surface === "curated"
          ? [...DEFAULT_STDIO_MCP_TOOLSETS]
          : [];
    ctx.out.ok({
      read_only: readOnly,
      surface,
      supported_surfaces: SUPPORTED_MCP_SURFACES,
      toolsets: effectiveToolsets,
      default_toolsets: DEFAULT_STDIO_MCP_TOOLSETS,
      available_toolsets: STDIO_MCP_TOOLSETS,
      total: tools.length,
      ...(surface === "full" ? { excluded_leaves: Array.from(MCP_EXCLUDED_LEAVES).sort() } : {}),
      tools: tools.map((t) => ({
        name: t.name,
        cli_leaf: t.annotations && t.annotations.title,
        read_only: Boolean(t.annotations && t.annotations.readOnlyHint),
        destructive: Boolean(t.annotations && t.annotations.destructiveHint),
        description: t.description,
      })),
    });
    return;
  }

  if (action === "remote") {
    const parsed = parseMcpRemoteFlags(rawRest, ctx.flags);
    const base = resolveBaseUrl(ctx.flags && ctx.flags.baseUrl);
    if (!base.value) {
      throw new ConfigError("base_url is not configured; pass --base-url <url>", {
        subtype: "missing_base_url",
      });
    }
    const endpoint = buildRemoteMcpUrl(base.value, parsed.toolsets);
    const payload = {
      endpoint,
      base_url: base.value,
      transport: "streamable-http",
      toolsets: parsed.toolsets,
      available_toolsets: REMOTE_MCP_TOOLSETS,
      oauth_discovery: {
        prm_url: joinUrl(base.value, "/.well-known/oauth-protected-resource/api/mcp"),
        as_url: joinUrl(base.value, "/.well-known/oauth-authorization-server"),
      },
    };
    if (parsed.check) {
      const discovery = await discoverRemoteMcp(base.value, { toolsets: parsed.toolsets });
      payload.discovery = discovery;
      payload.ready = discovery.ready;
    }
    ctx.out.ok(payload);
    return;
  }

  if (action === "help") {
    ctx.out.ok({
      usage:
        "omnimux mcp serve [--surface curated|full] [--toolsets <csv>] [--read-only] [--base-url <url>] | omnimux mcp tools [--surface curated|full] [--toolsets <csv>] [--read-only] | omnimux mcp remote [--toolsets <csv>] [--check] [--base-url <url>]",
      subcommands: ["serve", "tools", "remote"],
      default_surface: DEFAULT_MCP_SURFACE,
      supported_surfaces: SUPPORTED_MCP_SURFACES,
      default_toolsets: DEFAULT_STDIO_MCP_TOOLSETS,
      available_toolsets: STDIO_MCP_TOOLSETS,
    });
    return;
  }

  throw new UsageError(`unknown mcp subcommand: ${action} (use serve, tools, or remote)`, {
    subtype: "invalid_argument",
    recovery: { command: "omnimux", args: ["mcp", "tools"] },
  });
}

module.exports = { run, parseMcpFlags, parseMcpRemoteFlags };
