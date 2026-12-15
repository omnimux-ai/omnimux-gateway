/**
 * Shared helpers for OmniMux Remote Streamable HTTP MCP (/api/mcp) discovery and toolsets.
 */

const { fetchJson, joinUrl } = require("./http");
const { UsageError } = require("./errors");
const { sanitize } = require("./mask");

const REMOTE_MCP_TOOLSETS = [
  "account",
  "media",
  "influencer",
  "inspiration",
  "social",
  "research",
  "relay",
];

function normalizeToolsets(raw) {
  if (raw === undefined || raw === null || raw === false) return [];
  if (Array.isArray(raw) && raw.length === 0) return [];
  if (typeof raw === "string" && raw.trim() === "") {
    throw new UsageError(
      `--toolsets cannot be empty (valid: ${REMOTE_MCP_TOOLSETS.join(", ")})`,
      { param: "--toolsets" }
    );
  }
  const items = Array.isArray(raw)
    ? raw.flatMap((v) => String(v).split(","))
    : String(raw).split(",");
  const seen = new Set();
  const out = [];
  for (const part of items) {
    const t = part.trim().toLowerCase();
    if (!t) continue;
    if (!REMOTE_MCP_TOOLSETS.includes(t)) {
      throw new UsageError(
        `unknown remote MCP toolset: ${t} (valid: ${REMOTE_MCP_TOOLSETS.join(", ")})`,
        { param: "--toolsets" }
      );
    }
    if (!seen.has(t)) {
      seen.add(t);
      out.push(t);
    }
  }
  if (out.length === 0) {
    throw new UsageError(
      `--toolsets cannot be empty (valid: ${REMOTE_MCP_TOOLSETS.join(", ")})`,
      { param: "--toolsets" }
    );
  }
  return out;
}

function buildRemoteMcpUrl(baseUrl, toolsets = []) {
  const endpoint = joinUrl(baseUrl, "/api/mcp");
  const normalized = normalizeToolsets(toolsets);
  if (normalized.length === 0) return endpoint;
  return `${endpoint}?toolsets=${normalized.join(",")}`;
}

async function discoverRemoteMcp(baseUrl, options = {}) {
  const timeoutMs = Number.isFinite(options.timeoutMs) ? options.timeoutMs : 5000;
  const prmUrl = joinUrl(baseUrl, "/.well-known/oauth-protected-resource/api/mcp");
  const asUrl = joinUrl(baseUrl, "/.well-known/oauth-authorization-server");
  const result = {
    endpoint: buildRemoteMcpUrl(baseUrl, options.toolsets),
    prm_url: prmUrl,
    as_url: asUrl,
    prm_ok: false,
    as_ok: false,
    pkce_s256: false,
    ready: false,
    resource: null,
    issuer: null,
    authorization_endpoint: null,
    token_endpoint: null,
    registration_endpoint: null,
    scopes_supported: null,
  };

  const [prmOutcome, asOutcome] = await Promise.all([
    fetchJson(prmUrl, { timeoutMs }).then(
      (res) => ({ ok: true, res }),
      (err) => ({ ok: false, err })
    ),
    fetchJson(asUrl, { timeoutMs }).then(
      (res) => ({ ok: true, res }),
      (err) => ({ ok: false, err })
    ),
  ]);

  if (prmOutcome.ok) {
    const prmRes = prmOutcome.res;
    if (prmRes.ok && prmRes.json && typeof prmRes.json === "object") {
      result.prm_ok = true;
      result.resource = prmRes.json.resource || null;
      result.scopes_supported = Array.isArray(prmRes.json.scopes_supported)
        ? prmRes.json.scopes_supported
        : null;
    } else {
      result.prm_error = `http_${prmRes.status}`;
    }
  } else {
    result.prm_error = sanitize(
      prmOutcome.err && prmOutcome.err.message ? prmOutcome.err.message : "network error"
    );
  }

  if (asOutcome.ok) {
    const asRes = asOutcome.res;
    if (asRes.ok && asRes.json && typeof asRes.json === "object") {
      result.as_ok = true;
      result.issuer = asRes.json.issuer || null;
      result.authorization_endpoint = asRes.json.authorization_endpoint || null;
      result.token_endpoint = asRes.json.token_endpoint || null;
      result.registration_endpoint = asRes.json.registration_endpoint || null;
      const methods = Array.isArray(asRes.json.code_challenge_methods_supported)
        ? asRes.json.code_challenge_methods_supported
        : [];
      result.pkce_s256 = methods.includes("S256");
    } else {
      result.as_error = `http_${asRes.status}`;
    }
  } else {
    result.as_error = sanitize(
      asOutcome.err && asOutcome.err.message ? asOutcome.err.message : "network error"
    );
  }

  result.ready = Boolean(result.prm_ok && result.as_ok && result.pkce_s256);
  return result;
}

module.exports = {
  REMOTE_MCP_TOOLSETS,
  normalizeToolsets,
  buildRemoteMcpUrl,
  discoverRemoteMcp,
};
