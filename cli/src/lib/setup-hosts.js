/**
 * Multi-host MCP & skill setup adapters and diagnostics for @omnimux/cli.
 *
 * Security invariants:
 * - Never executes a shell when checking PATH or calling host CLIs (uses fs + execFileSync).
 * - Never writes secrets (access_token / sk- keys) into host configuration files.
 * - Refuses to overwrite malformed JSON files; uses atomic temp + rename writes.
 * - Leaves Antigravity's managed mcp_config.json untouched unless an explicit --config-file is given.
 */

const fs = require("fs");
const path = require("path");
const { execFileSync } = require("child_process");

const PKG = require("../../package.json");
const { ConfigError, UsageError } = require("./errors");
const { resolveBaseUrl, resolveUserId } = require("./config");
const { resolveAccessToken } = require("./secrets");
const skillLib = require("./skill");
const { normalizeToolsets, buildRemoteMcpUrl } = require("./remote-mcp");
const {
  DEFAULT_MCP_SURFACE,
  normalizeMcpSurface,
  normalizeStdioToolsets,
} = require("./mcp-tools");

const SUPPORTED_HOSTS = ["claude", "codex", "cursor", "workbuddy", "antigravity", "generic"];
const SUPPORTED_TRANSPORTS = ["stdio", "http"];
const SECRET_LEAK_PATTERNS = [
  /(?<![A-Za-z0-9_-])sk-[A-Za-z0-9_-]{4,}/,
  /\bOMNIMUX_ACCESS_TOKEN\b/,
  /\bBearer\s+[A-Za-z0-9_.\-/+=]{4,}/i,
];

function resolveExecutableOnPath(binName) {
  const pathEnv = process.env.PATH || "";
  const dirs = pathEnv.split(path.delimiter).filter(Boolean);
  const isWin = process.platform === "win32";
  const exts = isWin ? [".exe", ".cmd", ".bat", ""] : [""];
  for (const dir of dirs) {
    for (const ext of exts) {
      const full = path.join(dir, binName + ext);
      try {
        if (!fs.statSync(full).isFile()) continue;
        if (!isWin) fs.accessSync(full, fs.constants.X_OK);
        return full;
      } catch {
        // continue scanning PATH
      }
    }
  }
  return null;
}

function detectInstallChannel() {
  const scriptPath = path.resolve(__dirname, "..", "bin.js");
  const argv1 = String((process.argv && process.argv[1]) || "");
  if (argv1.startsWith("/$bunfs/") || argv1.startsWith("B:/~BUN/") || !fs.existsSync(scriptPath)) {
    return "binary";
  }
  if (scriptPath.replace(/\\/g, "/").includes("/node_modules/@omnimux/cli/")) {
    return "npm";
  }
  return "source";
}

function resolveCliInvocation() {
  const channel = detectInstallChannel();
  const onPath = resolveExecutableOnPath("omnimux");
  if (onPath) {
    return { command: "omnimux", argsPrefix: [], installChannel: channel, resolvedPath: onPath };
  }
  if (channel === "binary") {
    return {
      command: process.execPath,
      argsPrefix: [],
      installChannel: channel,
      resolvedPath: process.execPath,
    };
  }
  const scriptPath = path.resolve(__dirname, "..", "bin.js");
  return {
    command: process.execPath,
    argsPrefix: [scriptPath],
    installChannel: channel,
    resolvedPath: scriptPath,
  };
}

function buildMcpServerEntry(options = {}) {
  const inv = options.invocation || resolveCliInvocation();
  const args = [...inv.argsPrefix, "mcp", "serve"];
  const surface = normalizeMcpSurface(options.surface);
  if (surface !== DEFAULT_MCP_SURFACE) args.push("--surface", surface);
  const toolsets = normalizeStdioToolsets(options.toolsets);
  if (toolsets.length > 0) args.push("--toolsets", toolsets.join(","));
  if (options.readOnly) args.push("--read-only");
  if (options.baseUrl) args.push("--base-url", String(options.baseUrl));
  return {
    command: inv.command,
    args,
  };
}

function buildRemoteMcpEntry(options = {}) {
  const host = String(options.host || "").trim().toLowerCase();
  const url = buildRemoteMcpUrl(options.baseUrl, options.toolsets);
  if (host === "cursor") {
    return { url };
  }
  return {
    type: "http",
    url,
  };
}

function formatTomlString(value) {
  return JSON.stringify(String(value));
}

function buildCodexTomlSnippet(serverName, entry) {
  const lines = [
    `[mcp_servers.${serverName}]`,
    `command = ${formatTomlString(entry.command)}`,
    `args = [${entry.args.map(formatTomlString).join(", ")}]`,
  ];
  return lines.join("\n") + "\n";
}

function buildCodexHttpTomlSnippet(serverName, url) {
  const lines = [
    `[mcp_servers.${serverName}]`,
    `url = ${formatTomlString(url)}`,
  ];
  return lines.join("\n") + "\n";
}

function assertNoSecretsInText(text) {
  if (SECRET_LEAK_PATTERNS.some((re) => re.test(text))) {
    throw new ConfigError("refusing to write configuration containing secret material", {
      subtype: "secret_policy",
    });
  }
}

function readJsonObjectIfExists(filePath) {
  if (!fs.existsSync(filePath)) return { exists: false, data: {}, mode: 0o600 };
  const stat = fs.statSync(filePath);
  const rawText = fs.readFileSync(filePath, "utf8");
  if (!rawText.trim()) return { exists: true, data: {}, mode: stat.mode & 0o777 };
  let parsed;
  try {
    parsed = JSON.parse(rawText);
  } catch (err) {
    throw new ConfigError(`refusing to overwrite invalid JSON config file: ${filePath} (${err.message})`, {
      subtype: "invalid_config_json",
    });
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new ConfigError(`refusing to overwrite non-object JSON config file: ${filePath}`, {
      subtype: "invalid_config_json",
    });
  }
  return { exists: true, data: parsed, mode: stat.mode & 0o777 };
}

function previewMergedMcpJson(filePath, serverName, serverEntry) {
  const { exists, data } = readJsonObjectIfExists(filePath);
  if (
    data.mcpServers !== undefined &&
    (data.mcpServers === null || typeof data.mcpServers !== "object" || Array.isArray(data.mcpServers))
  ) {
    throw new ConfigError(`refusing to overwrite config with non-object mcpServers: ${filePath}`, {
      subtype: "invalid_config_json",
    });
  }
  const existingServers = data.mcpServers || {};
  const next = {
    ...data,
    mcpServers: {
      ...existingServers,
      [serverName]: serverEntry,
    },
  };
  const serialized = JSON.stringify(next, null, 2) + "\n";
  assertNoSecretsInText(serialized);
  return { exists, next, serialized };
}

function mergeMcpJsonFile(filePath, serverName, serverEntry) {
  const resolved = path.resolve(filePath);
  const { exists, mode } = readJsonObjectIfExists(resolved);
  const { serialized } = previewMergedMcpJson(resolved, serverName, serverEntry);
  const dir = path.dirname(resolved);
  fs.mkdirSync(dir, { recursive: true });
  const tmpPath = path.join(
    dir,
    `.${path.basename(resolved)}.tmp-${process.pid}-${Date.now()}-${Math.random().toString(16).slice(2, 8)}`
  );
  const targetMode = exists ? mode || 0o600 : 0o600;
  fs.writeFileSync(tmpPath, serialized, { mode: targetMode });
  fs.renameSync(tmpPath, resolved);
  return { path: resolved, updated: true, existed: exists };
}

function hostConfigTargets({ scope, cwd, configFile }) {
  const homeDir = skillLib.resolveHomeDir();
  const workbuddyRoot = process.env.WORKBUDDY_CONFIG_DIR
    ? path.resolve(String(process.env.WORKBUDDY_CONFIG_DIR))
    : path.join(homeDir, ".workbuddy");
  const claudeHome = process.env.CLAUDE_CONFIG_DIR
    ? path.resolve(String(process.env.CLAUDE_CONFIG_DIR))
    : path.join(homeDir, ".claude");
  const codexHome = process.env.CODEX_HOME
    ? path.resolve(String(process.env.CODEX_HOME))
    : path.join(homeDir, ".codex");

  return {
    claude: {
      cli: resolveExecutableOnPath("claude"),
      projectFile: path.join(cwd, ".mcp.json"),
      userHintFile: path.join(claudeHome, ".claude.json"),
      explicitFile: configFile ? path.resolve(configFile) : null,
    },
    codex: {
      cli: resolveExecutableOnPath("codex"),
      configToml: path.join(codexHome, "config.toml"),
      explicitFile: configFile ? path.resolve(configFile) : null,
    },
    cursor: {
      targetFile: configFile
        ? path.resolve(configFile)
        : scope === "project"
          ? path.join(cwd, ".cursor", "mcp.json")
          : path.join(homeDir, ".cursor", "mcp.json"),
    },
    workbuddy: {
      targetFile: configFile
        ? path.resolve(configFile)
        : path.join(workbuddyRoot, "mcp.json"),
    },
    antigravity: {
      targetFile: configFile ? path.resolve(configFile) : null,
      managedConfig: path.join(homeDir, ".gemini", "config", "mcp_config.json"),
    },
    generic: {
      targetFile: configFile ? path.resolve(configFile) : null,
    },
  };
}

function planHostSetup(options = {}) {
  const host = String(options.host || "").trim().toLowerCase();
  if (!SUPPORTED_HOSTS.includes(host)) {
    throw new UsageError(
      `unsupported host "${options.host || ""}"; expected one of: ${SUPPORTED_HOSTS.join(", ")}`,
      { param: "--host" }
    );
  }
  const scope = String(options.scope || "user").trim().toLowerCase();
  if (scope !== "user" && scope !== "project") {
    throw new UsageError("--scope must be user or project", { param: "--scope" });
  }
  const transport =
    options.transport === undefined || options.transport === null
      ? "stdio"
      : String(options.transport).trim().toLowerCase();
  if (!SUPPORTED_TRANSPORTS.includes(transport)) {
    throw new UsageError(
      `unsupported transport "${options.transport || ""}"; expected one of: ${SUPPORTED_TRANSPORTS.join(", ")}`,
      { param: "--transport" }
    );
  }
  const isHttp = transport === "http";
  if (isHttp && options.surface !== undefined && options.surface !== null && options.surface !== false) {
    throw new UsageError("--surface is only supported with --transport stdio", { param: "--surface" });
  }
  if (isHttp && options.readOnly) {
    throw new UsageError(
      "--read-only is not supported with --transport http (remote /api/mcp enforces OAuth scopes server-side)",
      { param: "--read-only" }
    );
  }
  const toolsets = isHttp
    ? normalizeToolsets(options.toolsets)
    : normalizeStdioToolsets(options.toolsets);
  const surface = isHttp ? null : normalizeMcpSurface(options.surface);

  const cwd = options.cwd || process.cwd();
  let remoteUrl = null;
  let entry;
  if (isHttp) {
    const resolvedBase = resolveBaseUrl(options.baseUrl);
    if (!resolvedBase.value) {
      throw new ConfigError("base_url is required for --transport http; pass --base-url <url>", {
        subtype: "missing_base_url",
      });
    }
    remoteUrl = buildRemoteMcpUrl(resolvedBase.value, toolsets);
    entry = buildRemoteMcpEntry({ baseUrl: resolvedBase.value, toolsets, host });
  } else {
    entry = buildMcpServerEntry({
      readOnly: Boolean(options.readOnly),
      surface,
      toolsets,
      baseUrl: options.baseUrl ? String(options.baseUrl) : "",
    });
  }
  const targets = hostConfigTargets({ scope, cwd, configFile: options.configFile });
  const jsonSnippet = { mcpServers: { omnimux: entry } };
  assertNoSecretsInText(JSON.stringify(jsonSnippet));

  let action = "snippet";
  let targetPath = null;
  let command = null;
  let tomlSnippet = null;
  let note = "";
  let mcpScope;

  if (host === "claude") {
    const cliArgs =
      transport === "http"
        ? ["mcp", "add", "--transport", "http", "-s", scope, "omnimux", remoteUrl]
        : ["mcp", "add-json", "-s", scope, "omnimux", JSON.stringify(entry)];
    if (targets.claude.explicitFile) {
      action = "write_json";
      targetPath = targets.claude.explicitFile;
      previewMergedMcpJson(targetPath, "omnimux", entry);
    } else if (targets.claude.cli) {
      action = "exec_cli";
      command = { bin: "claude", args: cliArgs };
    } else if (scope === "project") {
      action = "write_json";
      targetPath = targets.claude.projectFile;
      previewMergedMcpJson(targetPath, "omnimux", entry);
    } else {
      action = "snippet";
      command = { bin: "claude", args: cliArgs };
      note = "claude CLI not found on PATH; run the manual command or pass --scope project / --config-file";
    }
  } else if (host === "codex") {
    const cliArgs =
      transport === "http"
        ? ["mcp", "add", "omnimux", "--url", remoteUrl]
        : ["mcp", "add", "omnimux", "--", entry.command, ...entry.args];
    tomlSnippet =
      transport === "http"
        ? buildCodexHttpTomlSnippet("omnimux", remoteUrl)
        : buildCodexTomlSnippet("omnimux", entry);
    if (targets.codex.explicitFile) {
      action = "write_json";
      targetPath = targets.codex.explicitFile;
      previewMergedMcpJson(targetPath, "omnimux", entry);
    } else if (targets.codex.cli) {
      action = "exec_cli";
      command = { bin: "codex", args: cliArgs };
      if (scope === "project") {
        mcpScope = "user";
        note = `Codex MCP registration writes user-level ${targets.codex.configToml}; skills still respect --scope project.`;
      }
    } else {
      action = "snippet";
      command = { bin: "codex", args: cliArgs };
      mcpScope = "user";
      note =
        scope === "project"
          ? `codex CLI not found on PATH; paste the user-level TOML snippet into ${targets.codex.configToml} (skills still respect --scope project).`
          : `codex CLI not found on PATH; paste the TOML snippet into ${targets.codex.configToml}`;
    }
  } else if (host === "cursor") {
    action = "write_json";
    targetPath = targets.cursor.targetFile;
    previewMergedMcpJson(targetPath, "omnimux", entry);
  } else if (host === "workbuddy") {
    action = "write_json";
    targetPath = targets.workbuddy.targetFile;
    previewMergedMcpJson(targetPath, "omnimux", entry);
  } else if (host === "antigravity") {
    if (targets.antigravity.targetFile) {
      action = "write_json";
      targetPath = targets.antigravity.targetFile;
      previewMergedMcpJson(targetPath, "omnimux", entry);
    } else {
      action = "snippet";
      note =
        "Antigravity manages MCP plugins in Customizations / Plugins Manager; Managed mcp_config.json is never modified automatically unless --config-file is passed.";
    }
  } else if (host === "generic") {
    if (targets.generic.targetFile) {
      action = "write_json";
      targetPath = targets.generic.targetFile;
      previewMergedMcpJson(targetPath, "omnimux", entry);
    } else {
      action = "snippet";
      note = "Copy mcpServers.omnimux into your MCP client config or pass --config-file <path>.";
    }
  }

  return {
    host,
    scope,
    transport,
    ...(surface ? { surface } : {}),
    ...(toolsets.length > 0 ? { toolsets } : {}),
    ...(mcpScope ? { mcp_scope: mcpScope } : {}),
    read_only: Boolean(options.readOnly),
    action,
    ...(targetPath ? { target_path: targetPath } : {}),
    ...(command ? { command } : {}),
    ...(note ? { note } : {}),
    mcp_server: entry,
    json_snippet: jsonSnippet,
    ...(tomlSnippet ? { toml_snippet: tomlSnippet } : {}),
  };
}

function applyHostSetup(options = {}) {
  const plan = planHostSetup(options);
  if (plan.action === "write_json" && plan.target_path) {
    const merged = mergeMcpJsonFile(plan.target_path, "omnimux", plan.mcp_server);
    return {
      ...plan,
      applied: true,
      written: true,
      file: merged,
    };
  }
  if (plan.action === "exec_cli" && plan.command) {
    const binPath = resolveExecutableOnPath(plan.command.bin);
    if (!binPath) {
      throw new ConfigError(`${plan.command.bin} CLI disappeared from PATH`, {
        subtype: "host_cli_missing",
      });
    }
    const output = execFileSync(binPath, plan.command.args, {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
      windowsHide: true,
    });
    return {
      ...plan,
      applied: true,
      written: false,
      cli_output: String(output || "").trim(),
    };
  }
  return {
    ...plan,
    applied: false,
    written: false,
  };
}

function inspectJsonServerPresent(filePath, serverName = "omnimux") {
  try {
    if (!fs.existsSync(filePath)) return false;
    const raw = JSON.parse(fs.readFileSync(filePath, "utf8"));
    return Boolean(
      raw &&
        typeof raw === "object" &&
        raw.mcpServers &&
        typeof raw.mcpServers === "object" &&
        Object.hasOwn(raw.mcpServers, serverName)
    );
  } catch {
    return false;
  }
}

function runSetupCheck(options = {}) {
  const cwd = options.cwd || process.cwd();
  const invocation = resolveCliInvocation();
  const baseUrlRes = resolveBaseUrl();
  const tokenRes = resolveAccessToken();
  const userIdRes = resolveUserId();
  const skillStatus = skillLib.skillStatus({ cwd });
  const skillCatalog = Array.isArray(skillStatus.catalog) ? skillStatus.catalog : [];
  const agentSkills = Array.isArray(skillStatus.agent_skills) ? skillStatus.agent_skills : [];
  const skillDrifts = Array.isArray(skillStatus.drifts) ? skillStatus.drifts : [];
  const pkgSkillRoot = skillStatus.package_skill || {};
  const targets = hostConfigTargets({ scope: "user", cwd, configFile: null });
  const projectTargets = hostConfigTargets({ scope: "project", cwd, configFile: null });

  return {
    cli_version: PKG.version,
    runtime: {
      engine: typeof Bun !== "undefined" ? "bun" : "node",
      version: typeof Bun !== "undefined" ? Bun.version : process.version,
      platform: process.platform,
      arch: process.arch,
    },
    install_channel: invocation.installChannel,
    cli_command: invocation.command,
    mcp_server_entry: buildMcpServerEntry({ invocation }),
    auth: {
      base_url: baseUrlRes.value,
      base_url_source: baseUrlRes.source,
      access_token_present: Boolean(tokenRes.value),
      access_token_source: tokenRes.source,
      user_id_present: Boolean(userIdRes.value),
      user_id_source: userIdRes.source,
    },
    skills: {
      package_available: Boolean(
        (pkgSkillRoot.skillRoot || pkgSkillRoot.source === "embedded") && skillCatalog.length > 0
      ),
      package_skill_count: skillCatalog.length,
      package_source: pkgSkillRoot.source || null,
      user_installed: agentSkills.filter((a) => a && a.scope === "user").length,
      project_installed: agentSkills.filter((a) => a && a.scope === "project").length,
      drift: skillDrifts.length > 0,
      drift_count: skillDrifts.length,
    },
    hosts: {
      claude: {
        cli_detected: Boolean(targets.claude.cli),
        project_mcp_configured: inspectJsonServerPresent(projectTargets.claude.projectFile),
      },
      codex: {
        cli_detected: Boolean(targets.codex.cli),
        config_toml_exists: fs.existsSync(targets.codex.configToml),
      },
      cursor: {
        user_config_path: targets.cursor.targetFile,
        user_configured: inspectJsonServerPresent(targets.cursor.targetFile),
        project_config_path: projectTargets.cursor.targetFile,
        project_configured: inspectJsonServerPresent(projectTargets.cursor.targetFile),
      },
      workbuddy: {
        config_path: targets.workbuddy.targetFile,
        configured: inspectJsonServerPresent(targets.workbuddy.targetFile),
      },
      antigravity: {
        managed_config_exists: fs.existsSync(targets.antigravity.managedConfig),
        auto_write_supported: false,
      },
    },
  };
}

module.exports = {
  SUPPORTED_HOSTS,
  SUPPORTED_TRANSPORTS,
  resolveExecutableOnPath,
  detectInstallChannel,
  resolveCliInvocation,
  buildMcpServerEntry,
  buildRemoteMcpEntry,
  buildCodexTomlSnippet,
  buildCodexHttpTomlSnippet,
  mergeMcpJsonFile,
  planHostSetup,
  applyHostSetup,
  runSetupCheck,
};
