/**
 * omnimux mcp — Stdio Model Context Protocol server and exposed tool inventory.
 */

const { UsageError } = require("../lib/errors");
const { listMcpTools, MCP_EXCLUDED_LEAVES } = require("../lib/mcp-tools");
const { startMcpServer } = require("../lib/mcp-server");

function parseMcpFlags(args, globalFlags = {}) {
  let readOnly = Boolean(globalFlags.readOnly);
  const rest = [];
  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--read-only") {
      readOnly = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown mcp flag: ${a}`, { param: a });
    } else {
      rest.push(a);
    }
  }
  return { readOnly, rest };
}

async function run(ctx) {
  const [sub, ...rawRest] = ctx.args || [];
  const action = sub || "help";

  if (action === "serve") {
    const { readOnly, rest } = parseMcpFlags(rawRest, ctx.flags);
    if (rest.length) {
      throw new UsageError(`unexpected mcp serve argument: ${rest[0]}`);
    }
    await startMcpServer({
      readOnly,
      baseUrl: ctx.flags && ctx.flags.baseUrl ? String(ctx.flags.baseUrl) : "",
    });
    return;
  }

  if (action === "tools") {
    const { readOnly, rest } = parseMcpFlags(rawRest, ctx.flags);
    if (rest.length) {
      throw new UsageError(`unexpected mcp tools argument: ${rest[0]}`);
    }
    const tools = listMcpTools({ readOnly });
    ctx.out.ok({
      read_only: readOnly,
      total: tools.length,
      excluded_leaves: Array.from(MCP_EXCLUDED_LEAVES).sort(),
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

  if (action === "help") {
    ctx.out.ok({
      usage:
        "omnimux mcp serve [--read-only] [--base-url <url>] | omnimux mcp tools [--read-only]",
      subcommands: ["serve", "tools"],
    });
    return;
  }

  throw new UsageError(`unknown mcp subcommand: ${action} (use serve or tools)`, {
    subtype: "invalid_argument",
    recovery: { command: "omnimux", args: ["mcp", "tools"] },
  });
}

module.exports = { run, parseMcpFlags };
