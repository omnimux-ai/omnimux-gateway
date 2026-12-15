/**
 * Zero-dependency Stdio JSON-RPC 2.0 MCP Server for @omnimux/cli.
 *
 * Isolates every tools/call in a child CLI process (`execFile`, zero shell)
 * so stdout remains strictly clean JSON-RPC 2.0 frames and every existing
 * CLI security guarantee (risk gate, sk- masking, exit codes) is preserved.
 */

const fs = require("fs");
const path = require("path");
const readline = require("readline");
const { execFile } = require("child_process");

const PKG = require("../../package.json");
const { listMcpTools, findMcpTool, resolveMcpCall } = require("./mcp-tools");
const { sanitize } = require("./mask");
const { sanitizeDeep } = require("./output");
const { CONTRACT_VERSION, asCliError, toWireError } = require("./errors");
const skillLib = require("./skill");

const SUPPORTED_PROTOCOLS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
const DEFAULT_TIMEOUT_MS = 120 * 1000;
const WAIT_TIMEOUT_MS = 900 * 1000;
const MAX_OUTPUT_BYTES = 10 * 1024 * 1024;
const SKILL_URI_RE = /^omnimux:\/\/skills\/([a-zA-Z0-9][a-zA-Z0-9._-]{0,63})$/;

function resolveSelfInvocation() {
  const scriptPath = path.resolve(__dirname, "..", "bin.js");
  const argv1 = String((process.argv && process.argv[1]) || "");
  const isCompiledBinary =
    argv1.startsWith("/$bunfs/") ||
    argv1.startsWith("B:/~BUN/") ||
    !fs.existsSync(scriptPath);
  return isCompiledBinary
    ? { cmd: process.execPath, prefix: [] }
    : { cmd: process.execPath, prefix: [scriptPath] };
}

function timeoutForLeaf(leafName, rawParams) {
  if (leafName.endsWith(".wait")) {
    const requested =
      rawParams && typeof rawParams === "object" && !Array.isArray(rawParams) && typeof rawParams.timeout === "number"
        ? rawParams.timeout
        : 600;
    if (Number.isFinite(requested) && requested > 0) {
      return Math.min(Math.max((requested + 30) * 1000, DEFAULT_TIMEOUT_MS), WAIT_TIMEOUT_MS);
    }
    return WAIT_TIMEOUT_MS;
  }
  return DEFAULT_TIMEOUT_MS;
}

function invokeCliChild(argv, options = {}) {
  const { cmd, prefix } = resolveSelfInvocation();
  const baseArgs = ["--no-auto-update"];
  if (options.baseUrl) {
    baseArgs.push("--base-url", String(options.baseUrl));
  }
  const fullArgv = [...prefix, ...baseArgs, ...argv];
  const timeoutMs = options.timeoutMs || DEFAULT_TIMEOUT_MS;
  const env = {
    ...(options.env || process.env),
    OMNIMUX_AUTO_UPDATE: "0",
    OMNIMUX_NO_UPDATE_NOTIFIER: "1",
  };

  return new Promise((resolve) => {
    execFile(
      cmd,
      fullArgv,
      {
        env,
        timeout: timeoutMs,
        maxBuffer: MAX_OUTPUT_BYTES,
        windowsHide: true,
      },
      (err, stdout, stderr) => {
        const outText = String(stdout || "").trim();
        const errText = String(stderr || "").trim();
        const candidate = !err ? outText || errText : errText || outText;
        let envelope = null;
        if (candidate) {
          try {
            envelope = JSON.parse(candidate);
          } catch {
            envelope = null;
          }
        }
        if (envelope && typeof envelope === "object" && typeof envelope.ok === "boolean") {
          resolve({
            exitCode: err ? (typeof err.code === "number" ? err.code : 1) : 0,
            envelope: sanitizeDeep(envelope),
          });
          return;
        }
        const message = sanitize(
          (err && err.killed ? "tool execution timed out" : "") ||
            errText ||
            outText ||
            (err && err.message) ||
            "tool execution failed"
        );
        resolve({
          exitCode: err && typeof err.code === "number" ? err.code : 1,
          envelope: sanitizeDeep({
            ok: false,
            error: {
              type: err && err.killed ? "network" : "internal",
              subtype: err && err.killed ? "timeout" : "invalid_response",
              message,
              retryable: Boolean(err && err.killed),
            },
            meta: {
              command: options.leafName || "unknown",
              cli_version: PKG.version,
              contract_version: CONTRACT_VERSION,
            },
          }),
        });
      }
    );
  });
}

function listSkillResources() {
  const rootInfo = skillLib.resolvePackageSkillRoot();
  if (!rootInfo) {
    return [];
  }
  const skills = rootInfo.skillRoot
    ? skillLib.listPackageSkills(rootInfo.skillRoot)
    : rootInfo.embedded && rootInfo.embedded.skill
      ? [rootInfo.embedded.skill]
      : [];
  return skills.map((s) => ({
    uri: `omnimux://skills/${s.id}`,
    name: s.id,
    title: s.name || s.id,
    description: s.description || `OmniMux workflow guide: ${s.id}`,
    mimeType: "text/markdown",
  }));
}

function readSkillResource(uri, cwd) {
  const match = SKILL_URI_RE.exec(String(uri || ""));
  if (!match) {
    return null;
  }
  const id = match[1];
  const res = skillLib.readSkill(id, { cwd });
  if (!res || !res.success || typeof res.content !== "string") {
    return null;
  }
  return {
    contents: [
      {
        uri,
        mimeType: "text/markdown",
        text: sanitize(res.content),
      },
    ],
  };
}

function createMcpRequestHandler(options = {}) {
  const readOnly = Boolean(options.readOnly);
  const surface = options.surface;
  const toolsets = options.toolsets;
  const baseUrl = options.baseUrl ? String(options.baseUrl) : "";
  const cwd = options.cwd || process.cwd();
  const childRunner = options.invokeCliChild || invokeCliChild;

  return async function handleMessage(msg) {
    if (!msg || typeof msg !== "object" || Array.isArray(msg)) {
      return {
        jsonrpc: "2.0",
        id: null,
        error: { code: -32600, message: "Invalid Request" },
      };
    }

    const hasId = Object.hasOwn(msg, "id") && msg.id !== undefined;
    const id = hasId ? msg.id : null;
    const method = msg.method;

    if (msg.jsonrpc !== "2.0" || typeof method !== "string") {
      return hasId
        ? { jsonrpc: "2.0", id, error: { code: -32600, message: "Invalid Request" } }
        : null;
    }

    // Notifications require no JSON-RPC response.
    if (!hasId) {
      return null;
    }

    const params = msg.params && typeof msg.params === "object" ? msg.params : {};

    try {
      if (method === "initialize") {
        const clientVersion = String(params.protocolVersion || "");
        const protocolVersion = SUPPORTED_PROTOCOLS.includes(clientVersion)
          ? clientVersion
          : SUPPORTED_PROTOCOLS[0];
        return {
          jsonrpc: "2.0",
          id,
          result: {
            protocolVersion,
            capabilities: {
              tools: { listChanged: false },
              resources: { listChanged: false },
            },
            serverInfo: {
              name: "omnimux",
              version: PKG.version,
            },
          },
        };
      }

      if (method === "ping") {
        return { jsonrpc: "2.0", id, result: {} };
      }

      if (method === "tools/list") {
        return {
          jsonrpc: "2.0",
          id,
          result: {
            tools: listMcpTools({ readOnly, surface, toolsets }),
          },
        };
      }

      if (method === "tools/call") {
        const toolName = typeof params.name === "string" ? params.name : "";
        if (!toolName) {
          return {
            jsonrpc: "2.0",
            id,
            error: { code: -32602, message: "tools/call requires a non-empty tool name" },
          };
        }
        const descriptor = findMcpTool(toolName, { readOnly, surface, toolsets });
        if (!descriptor) {
          return {
            jsonrpc: "2.0",
            id,
            error: { code: -32602, message: `Unknown or disabled MCP tool: ${toolName}` },
          };
        }

        const rawArgs = params.arguments === undefined ? {} : params.arguments;
        let resolved;
        try {
          resolved = resolveMcpCall(descriptor, rawArgs);
        } catch (err) {
          const typed = toWireError(asCliError(err));
          const envelope = sanitizeDeep({
            ok: false,
            error: typed,
            meta: {
              command: descriptor.leaf ? descriptor.leaf.name : descriptor.toolName,
              cli_version: PKG.version,
              contract_version: CONTRACT_VERSION,
            },
          });
          return {
            jsonrpc: "2.0",
            id,
            result: {
              content: [{ type: "text", text: JSON.stringify(envelope) }],
              structuredContent: envelope,
              isError: true,
            },
          };
        }

        const { envelope } = await childRunner(resolved.argv, {
          baseUrl,
          leafName: resolved.leafName,
          timeoutMs: timeoutForLeaf(resolved.leafName, params.arguments),
          env: options.env,
        });

        return {
          jsonrpc: "2.0",
          id,
          result: {
            content: [{ type: "text", text: JSON.stringify(envelope) }],
            structuredContent: envelope,
            isError: envelope.ok !== true,
          },
        };
      }

      if (method === "resources/list") {
        return {
          jsonrpc: "2.0",
          id,
          result: {
            resources: listSkillResources(),
          },
        };
      }

      if (method === "resources/read") {
        const uri = typeof params.uri === "string" ? params.uri : "";
        if (!uri) {
          return {
            jsonrpc: "2.0",
            id,
            error: { code: -32602, message: "resources/read requires params.uri" },
          };
        }
        const payload = readSkillResource(uri, cwd);
        if (!payload) {
          return {
            jsonrpc: "2.0",
            id,
            error: { code: -32002, message: `Resource not found: ${uri}` },
          };
        }
        return {
          jsonrpc: "2.0",
          id,
          result: payload,
        };
      }

      return {
        jsonrpc: "2.0",
        id,
        error: { code: -32601, message: `Method not found: ${method}` },
      };
    } catch (err) {
      return {
        jsonrpc: "2.0",
        id,
        error: {
          code: -32603,
          message: sanitize(err instanceof Error ? err.message : String(err)),
        },
      };
    }
  };
}

function startMcpServer(options = {}) {
  const input = options.input || process.stdin;
  const output = options.output || process.stdout;
  const handler = createMcpRequestHandler(options);
  const debug = process.env.OMNIMUX_MCP_DEBUG === "1";

  let queueChain = Promise.resolve();

  function writeFrame(frame) {
    if (!frame) return;
    output.write(`${JSON.stringify(frame)}\n`);
  }

  return new Promise((resolve) => {
    const rl = readline.createInterface({
      input,
      crlfDelay: Infinity,
    });

    rl.on("line", (line) => {
      const trimmed = String(line || "").trim();
      if (!trimmed) return;
      let parsed;
      try {
        parsed = JSON.parse(trimmed);
      } catch {
        writeFrame({
          jsonrpc: "2.0",
          id: null,
          error: { code: -32700, message: "Parse error" },
        });
        return;
      }

      const task = Promise.resolve()
        .then(() => handler(parsed))
        .then((response) => {
          writeFrame(response);
        })
        .catch((err) => {
          if (debug) {
            process.stderr.write(`[omnimux-mcp] ${sanitize(String(err))}\n`);
          }
        });

      queueChain = queueChain.then(() => task);
    });

    rl.on("close", () => {
      queueChain.finally(() => resolve());
    });
  });
}

module.exports = {
  SUPPORTED_PROTOCOLS,
  resolveSelfInvocation,
  invokeCliChild,
  listSkillResources,
  readSkillResource,
  createMcpRequestHandler,
  startMcpServer,
};
