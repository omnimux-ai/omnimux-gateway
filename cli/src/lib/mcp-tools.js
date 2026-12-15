/**
 * Adapter from CLI leaf metadata (registry.js) to MCP Tool definitions and strict argv arrays.
 *
 * Security boundary:
 * - Never exposes token reveal/injection leaves, interactive auth mutators, config mutators,
 *   self-update mutators, or recursive mcp/setup leaves.
 * - Preserves confirm_yes (--yes) and dry_run (--dry-run) risk gates without bypassing CLI checks.
 */

const { listLeaves } = require("./registry");
const { UsageError } = require("./errors");

const MCP_EXCLUDED_LEAVES = new Set([
  "tokens.copy",
  "tokens.apply",
  "tokens.exec",
  "login",
  "logout",
  "config",
  "scan-config",
  "update",
  "doctor",
  "skill",
  "skill.status",
  "skill.install",
  "skill.update",
  "skill.uninstall",
  "mcp.serve",
  "mcp.tools",
  "mcp.remote",
  "setup",
  "setup.check",
  "inspiration",
  "help",
  "schema",
  "social",
  "hosted",
]);

const TRI_STATE_BOOLEANS = new Set([
  "identity-lock",
  "is-aigc",
  "allow-comment",
  "allow-duet",
  "allow-stitch",
  "commercial-content",
  "your-brand",
  "branded-content",
  "music-usage-confirmed",
  "refresh",
]);

const MCP_FLAG_PROP_OVERRIDES = {
  "files.upload:path": "upload_path",
};

const VALID_MCP_NAME = /^[a-zA-Z0-9_-]{1,64}$/;

function leafNameToMcpToolName(leafName) {
  return `omnimux_${String(leafName || "").replace(/[.-]/g, "_")}`;
}

function normalizePropName(rawName) {
  return String(rawName || "").replace(/^--/, "").replace(/-/g, "_");
}

function normalizeFlagToken(rawName) {
  return String(rawName || "").replace(/^--/, "");
}

function flagSchemaProperty(flag) {
  const rawType = String(flag.type || "string").toLowerCase();
  const description = flag.description || "";
  if (rawType.endsWith("[]")) {
    return {
      type: "array",
      items: { type: "string" },
      ...(description ? { description } : {}),
    };
  }
  if (rawType === "boolean") {
    return { type: "boolean", ...(description ? { description } : {}) };
  }
  if (rawType === "integer") {
    return { type: "integer", ...(description ? { description } : {}) };
  }
  if (rawType === "number") {
    return { type: "number", ...(description ? { description } : {}) };
  }
  if (rawType === "json" || rawType === "object") {
    return {
      type: "object",
      additionalProperties: true,
      ...(description ? { description: `${description} (JSON object)` } : {}),
    };
  }
  return { type: "string", ...(description ? { description } : {}) };
}

function compileLeafDescriptors(leaf) {
  const properties = {};
  const required = [];
  const bindings = [];

  const posList = leaf.args || leaf.positionals || [];
  for (const pos of posList) {
    const propName = normalizePropName(pos.name);
    properties[propName] = {
      type: pos.type === "integer" || pos.type === "number" ? pos.type : "string",
      ...(pos.description ? { description: pos.description } : {}),
    };
    if (pos.required) required.push(propName);
    bindings.push({ kind: "positional", propName, spec: pos });
  }

  for (const flag of leaf.flags || []) {
    const flagToken = normalizeFlagToken(flag.name);
    if (leaf.dryRun && flagToken === "dry-run") continue;
    if (leaf.risk === "high-risk-write" && flagToken === "yes") continue;
    const propName =
      MCP_FLAG_PROP_OVERRIDES[`${leaf.name}:${flagToken}`] || normalizePropName(flagToken);
    if (Object.hasOwn(properties, propName)) continue;
    properties[propName] = flagSchemaProperty(flag);
    if (flag.required) required.push(propName);
    bindings.push({ kind: "flag", propName, flagToken, spec: flag });
  }

  if (leaf.dryRun && !Object.hasOwn(properties, "dry_run")) {
    properties.dry_run = {
      type: "boolean",
      description: "Preview payload and validation offline without executing side effects (--dry-run)",
    };
    bindings.push({ kind: "dry_run", propName: "dry_run" });
  }

  if (leaf.risk === "high-risk-write" && !Object.hasOwn(properties, "confirm_yes")) {
    properties.confirm_yes = {
      type: "boolean",
      description:
        "Explicitly confirm this high-risk or billable operation after user approval (maps to --yes). Omit or set false to require confirmation.",
    };
    bindings.push({ kind: "confirm_yes", propName: "confirm_yes" });
  }

  return {
    toolName: leafNameToMcpToolName(leaf.name),
    leaf,
    bindings,
    inputSchema: {
      type: "object",
      properties,
      ...(required.length ? { required } : {}),
      additionalProperties: false,
    },
  };
}

function getExposedLeafDescriptors(options = {}) {
  const readOnly = Boolean(options.readOnly);
  const entries = [];
  const seenNames = new Set();

  for (const leaf of listLeaves()) {
    if (MCP_EXCLUDED_LEAVES.has(leaf.name)) continue;
    if (readOnly && leaf.risk !== "read") continue;
    const compiled = compileLeafDescriptors(leaf);
    if (!VALID_MCP_NAME.test(compiled.toolName)) {
      throw new Error(`invalid MCP tool name generated: ${compiled.toolName}`);
    }
    if (seenNames.has(compiled.toolName)) {
      throw new Error(`duplicate MCP tool name generated: ${compiled.toolName}`);
    }
    seenNames.add(compiled.toolName);
    entries.push(compiled);
  }
  return entries;
}

function leafToMcpTool(compiled) {
  const { toolName, leaf, inputSchema } = compiled;
  let description = leaf.description || leaf.name;
  if (leaf.risk === "high-risk-write") {
    description += " [Requires explicit user confirmation via confirm_yes=true, or use dry_run=true to preview]";
  }
  return {
    name: toolName,
    description,
    inputSchema,
    annotations: {
      title: leaf.name,
      readOnlyHint: leaf.risk === "read",
      destructiveHint: leaf.risk === "high-risk-write",
      idempotentHint: leaf.risk === "read",
      openWorldHint: leaf.auth !== "none",
    },
  };
}

function listMcpTools(options = {}) {
  return getExposedLeafDescriptors(options).map(leafToMcpTool);
}

function findMcpTool(toolName, options = {}) {
  const entries = getExposedLeafDescriptors(options);
  return entries.find((entry) => entry.toolName === toolName) || null;
}

function serializeScalar(value, propName) {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  throw new UsageError(`parameter "${propName}" must be a scalar value`, {
    subtype: "invalid_argument",
    param: propName,
  });
}

function buildArgvFromMcpCall(compiled, rawParams = {}) {
  if (rawParams === null || rawParams === undefined) rawParams = {};
  if (typeof rawParams !== "object" || Array.isArray(rawParams)) {
    throw new UsageError("tool arguments must be a JSON object", {
      subtype: "invalid_argument",
    });
  }

  const allowedKeys = new Set(compiled.bindings.map((b) => b.propName));
  for (const key of Object.keys(rawParams)) {
    if (!allowedKeys.has(key)) {
      throw new UsageError(`unknown tool parameter: ${key}`, {
        subtype: "invalid_argument",
        param: key,
      });
    }
  }

  const argv = compiled.leaf.name.split(".");

  for (const binding of compiled.bindings) {
    if (binding.kind !== "positional") continue;
    const val = rawParams[binding.propName];
    if (val === undefined || val === null || val === "") {
      if (binding.spec.required) {
        throw new UsageError(`missing required parameter: ${binding.propName}`, {
          subtype: "missing_required",
          param: binding.propName,
        });
      }
      continue;
    }
    const text = serializeScalar(val, binding.propName);
    if (!text) {
      throw new UsageError(`parameter "${binding.propName}" cannot be empty`, {
        subtype: "invalid_argument",
        param: binding.propName,
      });
    }
    argv.push(text);
  }

  for (const binding of compiled.bindings) {
    if (binding.kind !== "flag") continue;
    const val = rawParams[binding.propName];
    if (val === undefined || val === null) continue;
    const rawType = String(binding.spec.type || "string").toLowerCase();
    const token = binding.flagToken;

    if (rawType.endsWith("[]")) {
      const items = Array.isArray(val) ? val : [val];
      for (const item of items) {
        argv.push(`--${token}`, serializeScalar(item, binding.propName));
      }
      continue;
    }

    if (rawType === "boolean") {
      if (typeof val !== "boolean") {
        throw new UsageError(`parameter "${binding.propName}" must be a boolean`, {
          subtype: "invalid_argument",
          param: binding.propName,
        });
      }
      if (val === true) {
        argv.push(`--${token}`);
      } else if (TRI_STATE_BOOLEANS.has(token)) {
        argv.push(`--${token}=false`);
      }
      continue;
    }

    if (rawType === "json" || rawType === "object") {
      const text = typeof val === "string" ? val : JSON.stringify(val);
      argv.push(`--${token}`, text);
      continue;
    }

    if (rawType === "integer" || rawType === "number") {
      if (typeof val !== "number" || !Number.isFinite(val)) {
        throw new UsageError(`parameter "${binding.propName}" must be a finite ${rawType}`, {
          subtype: "invalid_argument",
          param: binding.propName,
        });
      }
      if (rawType === "integer" && !Number.isInteger(val)) {
        throw new UsageError(`parameter "${binding.propName}" must be an integer`, {
          subtype: "invalid_argument",
          param: binding.propName,
        });
      }
      argv.push(`--${token}=${val}`);
      continue;
    }

    const str = serializeScalar(val, binding.propName);
    argv.push(`--${token}`, str);
  }

  if (rawParams.dry_run !== undefined) {
    if (typeof rawParams.dry_run !== "boolean") {
      throw new UsageError('parameter "dry_run" must be a boolean', {
        subtype: "invalid_argument",
        param: "dry_run",
      });
    }
    if (rawParams.dry_run) argv.push("--dry-run");
  }

  if (rawParams.confirm_yes !== undefined) {
    if (typeof rawParams.confirm_yes !== "boolean") {
      throw new UsageError('parameter "confirm_yes" must be a boolean', {
        subtype: "invalid_argument",
        param: "confirm_yes",
      });
    }
    if (rawParams.confirm_yes) argv.push("--yes");
  }

  return argv;
}

module.exports = {
  MCP_EXCLUDED_LEAVES,
  leafNameToMcpToolName,
  listMcpTools,
  findMcpTool,
  buildArgvFromMcpCall,
};
