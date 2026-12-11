/**
 * Secret-safe API key resolution and `/v1/*` relay request helper.
 *
 * Keys are fetched in-memory right before invoking the gateway and NEVER written
 * to stdout, stderr, config files, or logs.
 */

const {
  fetchTokenKey,
  joinUrl,
  extractRequestId,
  classifyHttpFailure,
  classifyTransportFailure,
} = require("./http");
const { resolveDefaultTokenId, isBlank } = require("./config");
const { AuthError, UsageError } = require("./errors");
const { sanitize } = require("./mask");
const { sanitizeDeep } = require("./output");

function tokenMatchesModel(token, model) {
  if (!model || !token || !token.model_limits_enabled) return true;
  const raw = String(token.model_limits || "").trim();
  if (!raw) return true;
  const allowed = raw.split(",").map((s) => s.trim()).filter(Boolean);
  return allowed.includes(String(model).trim());
}

function tokenGroupsList(token) {
  const out = [];
  if (token && token.group) out.push(String(token.group).trim());
  if (token && Array.isArray(token.auto_groups)) {
    for (const g of token.auto_groups) {
      if (g) out.push(String(g).trim());
    }
  }
  return out;
}

/**
 * Pick the highest-priority enabled, unexpired, funded API token from a masked list.
 * @param {any[]} items
 * @param {{ model?: string, groups?: string[] }} [opts]
 * @returns {any|null}
 */
function pickBestToken(items, opts = {}) {
  if (!Array.isArray(items) || items.length === 0) return null;
  const nowSec = Math.floor(Date.now() / 1000);
  const preferredGroups = Array.isArray(opts.groups)
    ? opts.groups.map((g) => String(g).trim()).filter(Boolean)
    : [];

  const eligible = items.filter((tok) => {
    if (!tok || typeof tok !== "object") return false;
    if (tok.DeletedAt != null) return false;
    if (tok.status !== 1) return false;
    if (typeof tok.expired_time === "number" && tok.expired_time > 0 && tok.expired_time <= nowSec) {
      return false;
    }
    const unlimited = Boolean(tok.unlimited_quota);
    const remain = typeof tok.remain_quota === "number" ? tok.remain_quota : 0;
    if (!unlimited && remain <= 0) return false;
    if (!tokenMatchesModel(tok, opts.model)) return false;
    return true;
  });
  if (eligible.length === 0) return null;

  const scoreToken = (tok) => {
    let score = 0;
    const tGroups = tokenGroupsList(tok);
    if (preferredGroups.some((pg) => tGroups.includes(pg))) score += 100;
    if (String(tok.group || "").trim() === "auto") score += 40;
    if (String(tok.group || "").trim() === "default" || !String(tok.group || "").trim()) score += 25;
    if (tok.unlimited_quota) score += 20;
    if (tok.cross_group_retry) score += 5;
    return score;
  };

  eligible.sort((a, b) => {
    const diff = scoreToken(b) - scoreToken(a);
    if (diff !== 0) return diff;
    return Number(b.id || 0) - Number(a.id || 0);
  });
  return eligible[0];
}

/**
 * Resolve an in-memory API key (`sk-...`) using:
 *   1. --token-id flag -> fetchTokenKey
 *   2. OMNIMUX_DEFAULT_TOKEN_ID env var -> fetchTokenKey
 *   3. OMNIMUX_API_KEY env var
 *   4. default_token_id config file -> fetchTokenKey
 *   5. auto-selected active token via masked GET /api/token/ -> fetchTokenKey
 *
 * @param {any} ctx
 * @param {{ tokenId?: string|number, model?: string, groups?: string[] }} [opts]
 * @returns {Promise<{ key: string, tokenId: number|null, source: string }>}
 */
async function resolveRelayApiKey(ctx, opts = {}) {
  const explicitId = opts.tokenId !== undefined && opts.tokenId !== null && String(opts.tokenId).trim() !== ""
    ? String(opts.tokenId).trim()
    : "";
  if (explicitId) {
    if (!/^[1-9]\d*$/.test(explicitId)) {
      throw new UsageError("--token-id must be a positive integer token id", { param: "--token-id" });
    }
    const key = await fetchTokenKey(ctx.auth, explicitId);
    return { key, tokenId: Number(explicitId), source: "flag" };
  }

  const defTok = resolveDefaultTokenId();
  if (defTok.value && defTok.source === "environment") {
    if (!/^[1-9]\d*$/.test(defTok.value)) {
      throw new UsageError("OMNIMUX_DEFAULT_TOKEN_ID must be a positive integer token id", { param: "OMNIMUX_DEFAULT_TOKEN_ID" });
    }
    const key = await fetchTokenKey(ctx.auth, defTok.value);
    return { key, tokenId: Number(defTok.value), source: defTok.source };
  }

  if (!isBlank(process.env.OMNIMUX_API_KEY)) {
    return { key: String(process.env.OMNIMUX_API_KEY).trim(), tokenId: null, source: "environment" };
  }

  if (defTok.value && /^[1-9]\d*$/.test(defTok.value)) {
    const key = await fetchTokenKey(ctx.auth, defTok.value);
    return { key, tokenId: Number(defTok.value), source: defTok.source };
  }

  const listRes = await ctx.api("GET", "/api/token/?p=0&page_size=50");
  const payload = listRes && listRes.data ? listRes.data : null;
  const items = Array.isArray(payload)
    ? payload
    : payload && Array.isArray(payload.items)
      ? payload.items
      : [];
  const chosen = pickBestToken(items, opts);
  if (!chosen || chosen.id == null) {
    throw new AuthError("no active API token found for /v1/* relay calls", {
      subtype: "api_token_missing",
      hint: "create an API token or pass --token-id <id>",
      recovery: { command: "omnimux", args: ["tokens", "create", "cli-default", "--group=auto"] },
    });
  }
  const key = await fetchTokenKey(ctx.auth, String(chosen.id));
  return { key, tokenId: Number(chosen.id), source: "auto" };
}

/**
 * Call a `/v1/*` gateway endpoint using an in-memory API key (`Bearer sk-...`).
 * Supports JSON, plain text/markdown, and binary responses.
 *
 * @param {any} ctx
 * @param {string} method
 * @param {string} urlPath
 * @param {any} [body]
 * @param {{ tokenId?: string|number, model?: string, groups?: string[], timeoutMs?: number, headers?: Record<string,string>, binary?: boolean }} [opts]
 */
async function relayRequest(ctx, method, urlPath, body = null, opts = {}) {
  const { key, tokenId, source } = await resolveRelayApiKey(ctx, {
    tokenId: opts.tokenId,
    model: opts.model || (body && typeof body === "object" ? body.model : undefined),
    groups: opts.groups,
  });

  const targetUrl = joinUrl(ctx.auth.baseUrl, urlPath);
  const timeoutMs = opts.timeoutMs || 120000;
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  const headers = {
    Authorization: `Bearer ${key}`,
    ...(opts.headers && typeof opts.headers === "object" ? opts.headers : {}),
  };

  let fetchBody;
  if (body != null) {
    if (typeof Buffer !== "undefined" && Buffer.isBuffer(body)) {
      fetchBody = body;
    } else if (typeof body === "string") {
      if (!headers["Content-Type"]) headers["Content-Type"] = "application/json";
      fetchBody = body;
    } else if (typeof FormData !== "undefined" && body instanceof FormData) {
      fetchBody = body;
    } else {
      if (!headers["Content-Type"]) headers["Content-Type"] = "application/json";
      fetchBody = JSON.stringify(body);
    }
  }

  let res;
  try {
    res = await fetch(targetUrl, {
      method,
      headers,
      body: fetchBody,
      signal: controller.signal,
    });
  } catch (err) {
    throw classifyTransportFailure(err, urlPath);
  } finally {
    clearTimeout(timer);
  }

  const contentType = String(res.headers.get("content-type") || "").toLowerCase();
  const isBinary =
    Boolean(opts.binary) ||
    contentType.startsWith("audio/") ||
    contentType.startsWith("video/") ||
    contentType.startsWith("image/") ||
    contentType.includes("application/octet-stream");

  if (isBinary && res.ok) {
    const ab = await res.arrayBuffer();
    const requestId = extractRequestId({ headers: res.headers }, null);
    return {
      status: res.status,
      contentType,
      requestId,
      tokenId,
      tokenSource: source,
      binary: true,
      bytes: Buffer.from(ab),
      json: null,
      text: "",
    };
  }

  const text = await res.text();
  let json = null;
  try {
    json = text ? JSON.parse(text) : null;
  } catch {
    json = null;
  }
  const requestId = extractRequestId({ headers: res.headers }, json);
  if (!res.ok) {
    throw classifyHttpFailure(res.status, json || { message: text ? text.slice(0, 400) : `HTTP ${res.status}` }, requestId);
  }

  let cleanText = text;
  if (json === null && typeof text === "string") {
    cleanText = sanitize(text);
  }
  return {
    status: res.status,
    contentType,
    requestId,
    tokenId,
    tokenSource: source,
    binary: false,
    bytes: null,
    json: json !== null ? sanitizeDeep(json) : null,
    text: cleanText,
  };
}

module.exports = {
  pickBestToken,
  resolveRelayApiKey,
  relayRequest,
};
