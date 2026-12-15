/**
 * omnimux doctor — environment, auth, skill-sync, and gateway diagnostics.
 *
 *   omnimux doctor [--offline] [--base-url <url>]
 *
 * Never prints secrets or raw sk- keys. Degraded checks are surfaced inside
 * the structured success payload so Agents can inspect every finding at once.
 */

const PKG = require("../../package.json");
const {
  resolveBaseUrl,
  resolveUserId,
  resolveDefaultTokenId,
  resolveAutoUpdate,
  safeHost,
  isBlank,
} = require("../lib/config");
const { resolveAccessToken, accessTokenMeta } = require("../lib/secrets");
const { detectInstallChannel } = require("../lib/update");
const { skillStatus } = require("../lib/skill");
const { fetchJson, joinUrl, apiRequest } = require("../lib/http");
const { discoverRemoteMcp } = require("../lib/remote-mcp");
const { UsageError } = require("../lib/errors");
const { sanitize } = require("../lib/mask");

function parseDoctorFlags(args, globalFlags = {}) {
  const opts = {
    offline: Boolean(globalFlags.offline),
  };
  for (let i = 0; i < (args || []).length; i++) {
    const a = String(args[i]);
    if (a === "--offline") {
      opts.offline = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for doctor: ${a}`, { param: a });
    } else {
      throw new UsageError(`unexpected argument for doctor: ${a}`, { param: "arg" });
    }
  }
  return opts;
}

function addCheck(checks, id, status, message, details = undefined) {
  const entry = { id, status, message };
  if (details !== undefined) entry.details = details;
  checks.push(entry);
}

async function run(ctx) {
  const opts = parseDoctorFlags(ctx.args || [], ctx.flags || {});
  const checks = [];
  const nextActions = [];

  const channelInfo = detectInstallChannel(process);
  const runtime = process.versions && process.versions.bun ? "bun" : "node";
  const cliInfo = {
    version: PKG.version,
    runtime,
    runtime_version: runtime === "bun" ? process.versions.bun : process.version,
    install_channel: channelInfo.channel,
    install_path: channelInfo.installPath || null,
  };
  addCheck(
    checks,
    "cli",
    channelInfo.channel === "unknown" ? "warn" : "pass",
    channelInfo.channel === "binary"
      ? "Standalone binary detected; embedded core omnimux skill is available (full library requires npm install -g @omnimux/cli or OMNIMUX_SKILL_SOURCE)"
      : `CLI ${PKG.version} running via ${runtime} (${channelInfo.channel})`,
    cliInfo
  );

  const base = resolveBaseUrl(ctx.flags && ctx.flags.baseUrl);
  const user = resolveUserId();
  const defTok = resolveDefaultTokenId();
  const autoUp = resolveAutoUpdate(ctx.flags || {});
  const configInfo = {
    base_url: base.value || null,
    base_url_host: safeHost(base.value) || null,
    base_url_source: base.source,
    user_id: user.value || null,
    user_id_source: user.source,
    default_token_id: defTok.value || null,
    default_token_id_source: defTok.source,
    auto_update: autoUp.value,
    auto_update_source: autoUp.source,
  };
  addCheck(
    checks,
    "config",
    base.value ? "pass" : "fail",
    base.value ? `Target gateway ${safeHost(base.value)} (${base.source})` : "base_url is not configured",
    configInfo
  );
  if (!base.value) {
    nextActions.push({ command: "omnimux", args: ["config", "set", "base_url", "https://omnimux.ai"] });
  }

  const token = resolveAccessToken();
  const tokenMeta = accessTokenMeta();
  const tokenVal = String(token.value || "");
  const looksLikeRelaySk = tokenVal.startsWith("sk-");
  let authStatus = "warn";
  let authMsg = "No access token configured; public catalog and pricing work, logged-in commands require omnimux login";
  if (!isBlank(tokenVal)) {
    if (looksLikeRelaySk) {
      authStatus = "warn";
      authMsg =
        "OMNIMUX_ACCESS_TOKEN or stored token begins with sk-; CLI commands expect an account access token from omnimux login, while sk- keys belong to /v1/* tokens";
      nextActions.push({ command: "omnimux", args: ["login", "--no-wait"] });
    } else if (!user.value) {
      authStatus = "warn";
      authMsg = "Access token is set without user_id; run omnimux login or set user_id";
      nextActions.push({ command: "omnimux", args: ["login", "--no-wait"] });
    } else {
      authStatus = "pass";
      authMsg = `Account credentials present (${tokenMeta.source})`;
    }
  } else {
    nextActions.push({ command: "omnimux", args: ["login", "--no-wait"] });
  }
  addCheck(checks, "auth", authStatus, authMsg, {
    access_token: tokenMeta,
    looks_like_sk_key: looksLikeRelaySk,
    user_id_present: Boolean(user.value),
  });

  if (!defTok.value && !isBlank(tokenVal) && !looksLikeRelaySk) {
    addCheck(
      checks,
      "default_token_id",
      "warn",
      "default_token_id is unset; omnimux run/read will auto-pick your first active API token or accept --token-id",
      { default_token_id: null }
    );
  } else {
    addCheck(
      checks,
      "default_token_id",
      "pass",
      defTok.value
        ? `default_token_id=${defTok.value} (${defTok.source})`
        : "default_token_id not set (optional until invoking /v1/* models)",
      { default_token_id: defTok.value || null, source: defTok.source }
    );
  }

  const st = skillStatus({ cwd: process.cwd() });
  const skillRootAvailable = Boolean(
    st.package_skill && (st.package_skill.skillRoot || st.package_skill.source === "embedded")
  );
  const installedCount = Array.isArray(st.agent_skills)
    ? st.agent_skills.filter((s) => s.inspect && s.inspect.exists).length
    : 0;
  const driftCount = Array.isArray(st.drifts) ? st.drifts.length : 0;
  let skillsStatus = "pass";
  let skillsMsg = `${installedCount} skill installation(s) active, 0 drift`;
  if (!skillRootAvailable && installedCount === 0) {
    skillsStatus = "warn";
    skillsMsg =
      "Package skill tree not found next to CLI; install via npm install -g @omnimux/cli or set OMNIMUX_SKILL_SOURCE";
  } else if (driftCount > 0) {
    skillsStatus = "warn";
    skillsMsg = `${driftCount} skill installation(s) out of sync`;
    nextActions.push({ command: "omnimux", args: ["skill", "update"] });
  } else if (installedCount === 0) {
    skillsStatus = "warn";
    skillsMsg = "No OmniMux skills installed yet";
    nextActions.push({ command: "omnimux", args: ["skill", "install", "--user", "--target", "auto"] });
  }
  addCheck(checks, "skills", skillsStatus, skillsMsg, {
    package_skill_available: skillRootAvailable,
    package_skill_source: st.package_skill ? st.package_skill.source : "missing",
    catalog_count: Array.isArray(st.catalog) ? st.catalog.length : 0,
    installed_count: installedCount,
    drift_count: driftCount,
    recommendation: st.recommendation || null,
  });

  const gatewayInfo = {
    checked: !opts.offline && Boolean(base.value),
    status_endpoint: null,
    auth_verified: null,
    username: null,
    group: null,
  };
  if (opts.offline || !base.value) {
    addCheck(
      checks,
      "gateway",
      opts.offline ? "skipped" : "fail",
      opts.offline ? "Skipped online gateway checks (--offline)" : "Skipped gateway check: missing base_url",
      gatewayInfo
    );
  } else {
    let statusOk = false;
    try {
      const statusRes = await fetchJson(joinUrl(base.value, "/api/status"), { timeoutMs: 10000 });
      statusOk = Boolean(statusRes.ok && statusRes.json && statusRes.json.success !== false);
      gatewayInfo.status_endpoint = statusOk ? "ok" : `http_${statusRes.status}`;
    } catch (err) {
      gatewayInfo.status_endpoint = "unreachable";
      gatewayInfo.status_error = sanitize(err && err.message ? err.message : "network error");
    }

    if (!statusOk) {
      addCheck(checks, "gateway", "fail", "Gateway /api/status check failed or unreachable", gatewayInfo);
    } else if (!isBlank(tokenVal) && user.value && !looksLikeRelaySk) {
      try {
        const selfRes = await apiRequest(
          { baseUrl: base.value, accessToken: tokenVal, userId: user.value },
          "GET",
          "/api/user/self",
          null,
          null,
          { timeoutMs: 10000 }
        );
        const u = (selfRes && selfRes.data) || {};
        gatewayInfo.auth_verified = true;
        gatewayInfo.username = u.username || null;
        gatewayInfo.group = u.group || null;
        addCheck(checks, "gateway", "pass", "Gateway reachable and credentials verified", gatewayInfo);
      } catch (err) {
        gatewayInfo.auth_verified = false;
        gatewayInfo.auth_error_type = err && err.type ? err.type : "api";
        gatewayInfo.auth_error_subtype = err && err.subtype ? err.subtype : "unknown";
        addCheck(
          checks,
          "gateway",
          "fail",
          "Gateway /api/status reachable, but credential verification failed; run omnimux login",
          gatewayInfo
        );
        nextActions.push({ command: "omnimux", args: ["login", "--no-wait"] });
      }
    } else {
      addCheck(
        checks,
        "gateway",
        "pass",
        "Gateway /api/status reachable (account auth skipped: credentials missing or sk- token)",
        gatewayInfo
      );
    }
  }

  if (opts.offline || !base.value) {
    addCheck(
      checks,
      "remote_mcp",
      "skipped",
      opts.offline ? "Skipped remote MCP discovery (--offline)" : "Skipped remote MCP discovery: missing base_url",
      {
        checked: false,
        endpoint: base.value ? joinUrl(base.value, "/api/mcp") : null,
      }
    );
  } else {
    const remoteInfo = await discoverRemoteMcp(base.value, { timeoutMs: 5000 });
    remoteInfo.checked = true;
    if (remoteInfo.ready) {
      addCheck(
        checks,
        "remote_mcp",
        "pass",
        "Remote /api/mcp OAuth 2.1 PRM and authorization server metadata ready (PKCE S256)",
        remoteInfo
      );
    } else {
      addCheck(
        checks,
        "remote_mcp",
        "warn",
        "Remote /api/mcp OAuth discovery unavailable or incomplete; local stdio MCP fallback remains available",
        remoteInfo
      );
    }
  }

  const summary = { pass: 0, warn: 0, fail: 0, skipped: 0 };
  for (const c of checks) {
    if (Object.prototype.hasOwnProperty.call(summary, c.status)) {
      summary[c.status]++;
    }
  }

  const payload = {
    healthy: summary.fail === 0 && !looksLikeRelaySk,
    offline: opts.offline,
    summary,
    checks,
    next_actions: nextActions,
  };
  if (ctx.out) ctx.out.ok(payload);
  else {
    const { printJson } = require("../lib/output");
    printJson(payload, ctx.flags);
  }
}

module.exports = { run, parseDoctorFlags };
