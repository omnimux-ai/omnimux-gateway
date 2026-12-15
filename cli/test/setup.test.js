const { test } = require("node:test");
const assert = require("node:assert/strict");
const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const {
  buildCodexTomlSnippet,
  mergeMcpJsonFile,
} = require("../src/lib/setup-hosts");

const BIN = path.join(__dirname, "..", "src", "bin.js");
const RUNTIME = process.execPath;

function makeSandbox() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-setup-test-"));
  const home = path.join(root, "home");
  const configDir = path.join(root, "config");
  const workbuddyDir = path.join(root, "workbuddy");
  const cwd = path.join(root, "project");
  fs.mkdirSync(home, { recursive: true });
  fs.mkdirSync(configDir, { recursive: true });
  fs.mkdirSync(cwd, { recursive: true });
  return { root, home, configDir, workbuddyDir, cwd };
}

function runSetup(sb, args, envOverrides = {}) {
  return spawnSync(RUNTIME, [BIN, "--no-auto-update", ...args], {
    cwd: sb.cwd,
    encoding: "utf8",
    env: {
      ...process.env,
      HOME: sb.home,
      USERPROFILE: sb.home,
      OMNIMUX_HOME: sb.home,
      OMNIMUX_CONFIG_DIR: sb.configDir,
      WORKBUDDY_CONFIG_DIR: sb.workbuddyDir,
      OMNIMUX_AUTO_UPDATE: "0",
      OMNIMUX_NO_UPDATE_NOTIFIER: "1",
      OMNIMUX_ACCESS_TOKEN: "",
      OMNIMUX_USER_ID: "",
      ...envOverrides,
    },
  });
}

test("setup check returns diagnostics without leaking secret token values", () => {
  const sb = makeSandbox();
  try {
    const fakeToken = ["sk", "live", "super", "secret", "value", "1234567890"].join("-");
    const r = runSetup(sb, ["setup", "check"], {
      OMNIMUX_ACCESS_TOKEN: fakeToken,
      OMNIMUX_USER_ID: "42",
    });
    assert.equal(r.status, 0, r.stderr);
    assert.equal(r.stderr, "");
    assert.ok(!r.stdout.includes(fakeToken.slice(0, 16)));
    const env = JSON.parse(r.stdout);
    assert.equal(env.ok, true);
    assert.equal(env.meta.command, "setup.check");
    assert.equal(env.data.auth.access_token_present, true);
    assert.equal(env.data.auth.user_id_present, true);
    assert.equal(env.data.skills.package_available, true);
    assert.ok(env.data.skills.package_skill_count >= 1);
    assert.equal(typeof env.data.skills.package_source, "string");
    assert.equal(env.data.skills.user_installed, 0);
    assert.equal(env.data.skills.project_installed, 0);
    assert.equal(env.data.skills.drift, false);
    assert.equal(env.data.skills.drift_count, 0);
    assert.ok(env.data.mcp_server_entry && Array.isArray(env.data.mcp_server_entry.args));
    assert.ok(env.data.mcp_server_entry.args.includes("mcp"));
    assert.ok(env.data.hosts && env.data.hosts.cursor && env.data.hosts.antigravity);
  } finally {
    fs.rmSync(sb.root, { recursive: true, force: true });
  }
});

test("setup requires --yes unless --dry-run or --print-config is passed", () => {
  const sb = makeSandbox();
  try {
    const noYes = runSetup(sb, ["setup", "--host", "cursor"]);
    assert.equal(noYes.status, 10, noYes.stdout + noYes.stderr);
    const errEnv = JSON.parse(noYes.stderr);
    assert.equal(errEnv.error.subtype, "confirmation_required");
    assert.equal(fs.existsSync(path.join(sb.home, ".cursor", "mcp.json")), false);

    const dry = runSetup(sb, ["setup", "--host", "cursor", "--dry-run", "--read-only"]);
    assert.equal(dry.status, 0, dry.stderr);
    const dryEnv = JSON.parse(dry.stdout);
    assert.equal(dryEnv.data.dry_run, true);
    assert.equal(dryEnv.data.read_only, true);
    assert.ok(dryEnv.data.mcp_server.args.includes("--read-only"));
    assert.equal(fs.existsSync(path.join(sb.home, ".cursor", "mcp.json")), false);

    const printed = runSetup(sb, ["setup", "--host", "codex", "--print-config"]);
    assert.equal(printed.status, 0, printed.stderr);
    const printEnv = JSON.parse(printed.stdout);
    assert.equal(printEnv.data.print_config, true);
    assert.match(printEnv.data.toml_snippet, /\[mcp_servers\.omnimux\]/);
  } finally {
    fs.rmSync(sb.root, { recursive: true, force: true });
  }
});

test("setup cursor --yes atomically merges existing mcp.json without clobbering siblings", () => {
  const sb = makeSandbox();
  try {
    const cursorPath = path.join(sb.home, ".cursor", "mcp.json");
    fs.mkdirSync(path.dirname(cursorPath), { recursive: true });
    fs.writeFileSync(
      cursorPath,
      JSON.stringify({
        theme: "midnight",
        mcpServers: {
          other_tool: { command: "npx", args: ["-y", "other-mcp"] },
        },
      })
    );

    const res = runSetup(sb, ["setup", "--host", "cursor", "--no-skills", "--yes"]);
    assert.equal(res.status, 0, res.stderr);
    const env = JSON.parse(res.stdout);
    assert.equal(env.ok, true);
    assert.equal(env.data.written, true);

    const merged = JSON.parse(fs.readFileSync(cursorPath, "utf8"));
    assert.equal(merged.theme, "midnight");
    assert.deepEqual(merged.mcpServers.other_tool, { command: "npx", args: ["-y", "other-mcp"] });
    assert.ok(merged.mcpServers.omnimux);
    assert.ok(merged.mcpServers.omnimux.args.includes("mcp"));
    assert.ok(merged.mcpServers.omnimux.args.includes("serve"));
    assert.ok(!fs.readFileSync(cursorPath, "utf8").includes("sk-"));
  } finally {
    fs.rmSync(sb.root, { recursive: true, force: true });
  }
});

test("setup workbuddy writes WORKBUDDY_CONFIG_DIR/mcp.json and antigravity stays snippet-only without --config-file", () => {
  const sb = makeSandbox();
  try {
    const wb = runSetup(sb, ["setup", "--host", "workbuddy", "--no-skills", "--yes"]);
    assert.equal(wb.status, 0, wb.stderr);
    const wbFile = path.join(sb.workbuddyDir, "mcp.json");
    assert.equal(fs.existsSync(wbFile), true);
    const wbCfg = JSON.parse(fs.readFileSync(wbFile, "utf8"));
    assert.ok(wbCfg.mcpServers.omnimux);

    const ag = runSetup(sb, ["setup", "--host", "antigravity", "--yes"]);
    assert.equal(ag.status, 0, ag.stderr);
    const agEnv = JSON.parse(ag.stdout);
    assert.equal(agEnv.data.written, false);
    assert.equal(agEnv.data.action, "snippet");
    assert.equal(fs.existsSync(path.join(sb.home, ".gemini", "config", "mcp_config.json")), false);

    const explicitPath = path.join(sb.root, "custom-mcp.json");
    const generic = runSetup(sb, [
      "setup",
      "--host",
      "generic",
      "--config-file",
      explicitPath,
      "--yes",
    ]);
    assert.equal(generic.status, 0, generic.stderr);
    assert.equal(fs.existsSync(explicitPath), true);
    assert.ok(JSON.parse(fs.readFileSync(explicitPath, "utf8")).mcpServers.omnimux);
  } finally {
    fs.rmSync(sb.root, { recursive: true, force: true });
  }
});

test("mergeMcpJsonFile refuses corrupt JSON files and refuses secret-bearing configs", () => {
  const sb = makeSandbox();
  try {
    const corruptFile = path.join(sb.root, "broken.json");
    fs.writeFileSync(corruptFile, "{ not valid json");

    assert.throws(
      () => mergeMcpJsonFile(corruptFile, "omnimux", { command: "omnimux", args: ["mcp", "serve"] }),
      /refusing to overwrite invalid JSON config file/
    );
    assert.equal(fs.readFileSync(corruptFile, "utf8"), "{ not valid json");

    const cleanFile = path.join(sb.root, "secret-check.json");
    assert.throws(
      () =>
        mergeMcpJsonFile(cleanFile, "omnimux", {
          command: "omnimux",
          args: ["mcp", "serve"],
          env: { TOKEN: ["sk", "leakedkey1234567890"].join("-") },
        }),
      /secret material/
    );
    assert.throws(
      () =>
        mergeMcpJsonFile(cleanFile, "omnimux", {
          command: "omnimux",
          args: ["mcp", "serve"],
          env: { TOKEN: ["sk", "live", "super", "secret", "value", "1234567890"].join("-") },
        }),
      /secret material/
    );
    assert.throws(
      () =>
        mergeMcpJsonFile(cleanFile, "omnimux", {
          command: "omnimux",
          args: ["mcp", "serve"],
          env: { AUTH: ["Bearer", "testtoken1234567890"].join(" ") },
        }),
      /secret material/
    );
    assert.equal(fs.existsSync(cleanFile), false);

    const badServersFile = path.join(sb.root, "bad-servers.json");
    fs.writeFileSync(badServersFile, JSON.stringify({ mcpServers: [] }));
    assert.throws(
      () => mergeMcpJsonFile(badServersFile, "omnimux", { command: "omnimux", args: ["mcp", "serve"] }),
      /non-object mcpServers/
    );
    assert.equal(fs.readFileSync(badServersFile, "utf8"), JSON.stringify({ mcpServers: [] }));

    const toml = buildCodexTomlSnippet("omnimux", {
      command: "omnimux",
      args: ["mcp", "serve", "--read-only"],
    });
    assert.match(toml, /command = "omnimux"/);
    assert.match(toml, /"--read-only"/);
  } finally {
    fs.rmSync(sb.root, { recursive: true, force: true });
  }
});
