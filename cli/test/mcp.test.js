const { test } = require("node:test");
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const http = require("node:http");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const {
  DEFAULT_STDIO_MCP_TOOLSETS,
  STDIO_MCP_TOOLSETS,
  MCP_EXCLUDED_LEAVES,
  leafNameToMcpToolName,
  listMcpTools,
  findMcpTool,
  resolveMcpCall,
  buildArgvFromMcpCall,
} = require("../src/lib/mcp-tools");
const { createMcpRequestHandler } = require("../src/lib/mcp-server");

const BIN = path.join(__dirname, "..", "src", "bin.js");
const RUNTIME = process.execPath;

function spawnMcpClient(extraArgs = [], envOverrides = {}) {
  const configDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-mcp-test-"));
  const child = spawn(RUNTIME, [BIN, "--no-auto-update", "mcp", "serve", ...extraArgs], {
    stdio: ["pipe", "pipe", "pipe"],
    env: {
      ...process.env,
      OMNIMUX_CONFIG_DIR: configDir,
      OMNIMUX_AUTO_UPDATE: "0",
      OMNIMUX_NO_UPDATE_NOTIFIER: "1",
      OMNIMUX_ACCESS_TOKEN: "",
      OMNIMUX_USER_ID: "",
      ...envOverrides,
    },
  });

  let stdoutBuf = "";
  let stderrBuf = "";
  const pending = new Map();

  child.stdout.setEncoding("utf8");
  child.stderr.setEncoding("utf8");
  child.stderr.on("data", (chunk) => {
    stderrBuf += chunk;
  });
  child.stdout.on("data", (chunk) => {
    stdoutBuf += chunk;
    for (;;) {
      const nl = stdoutBuf.indexOf("\n");
      if (nl < 0) break;
      const line = stdoutBuf.slice(0, nl).trim();
      stdoutBuf = stdoutBuf.slice(nl + 1);
      if (!line) continue;
      const msg = JSON.parse(line);
      if (msg.id !== undefined && pending.has(msg.id)) {
        const resolve = pending.get(msg.id);
        pending.delete(msg.id);
        resolve(msg);
      }
    }
  });

  let nextId = 1;
  function request(method, params = {}) {
    const id = nextId++;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error(`MCP request timed out for ${method}; stderr=${stderrBuf}`));
      }, 15000);
      pending.set(id, (msg) => {
        clearTimeout(timer);
        resolve(msg);
      });
      child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
    });
  }

  function notify(method, params = {}) {
    child.stdin.write(JSON.stringify({ jsonrpc: "2.0", method, params }) + "\n");
  }

  async function close() {
    child.stdin.end();
    await new Promise((resolve) => {
      child.once("exit", resolve);
      setTimeout(() => {
        try {
          child.kill("SIGKILL");
        } catch {}
        resolve();
      }, 2000);
    });
    fs.rmSync(configDir, { recursive: true, force: true });
  }

  return {
    request,
    notify,
    close,
    getStderr: () => stderrBuf,
  };
}

test("mcp-tools defaults to 18 curated domain tools (<=20 cap) with flat schemas, <=40 char names, and standalone assets", () => {
  assert.deepEqual(DEFAULT_STDIO_MCP_TOOLSETS, [
    "account",
    "media",
    "assets",
    "influencer",
    "inspiration",
    "social",
    "research",
    "relay",
  ]);
  assert.ok(STDIO_MCP_TOOLSETS.includes("hosted"));

  const curated = listMcpTools();
  assert.equal(curated.length, 18);
  assert.ok(curated.length <= 20, "curated default must stay well below 40/80 host limits");

  const names = new Set();
  for (const t of curated) {
    assert.ok(t.name.length <= 40, `tool name "${t.name}" exceeds 40 chars`);
    assert.ok(!names.has(t.name), `duplicate tool name ${t.name}`);
    names.add(t.name);
    assert.equal(t.inputSchema.type, "object");
    assert.equal(t.inputSchema.additionalProperties, false);
    const schemaJson = JSON.stringify(t.inputSchema);
    assert.ok(!/"\$(ref)"|"oneOf"|"anyOf"|"allOf"/.test(schemaJson), `nested schema forbidden in ${t.name}`);
  }

  for (const requiredName of [
    "omnimux_account_info",
    "omnimux_usage_logs",
    "omnimux_models_list",
    "omnimux_file_upload",
    "omnimux_task_get",
    "omnimux_web_read",
    "omnimux_assets_catalog",
    "omnimux_assets_list",
    "omnimux_assets_resolve",
    "omnimux_influencer_assets",
    "omnimux_influencer_create",
    "omnimux_influencer_analyze",
    "omnimux_inspiration_browse",
    "omnimux_inspiration_publish",
    "omnimux_social_accounts",
    "omnimux_social_post",
    "omnimux_research",
    "omnimux_relay_execute",
  ]) {
    assert.ok(names.has(requiredName), `missing default curated tool: ${requiredName}`);
  }
  assert.ok(!names.has("omnimux_hosted_read"));
  assert.ok(!names.has("omnimux_hosted_write"));

  const readOnlyCurated = listMcpTools({ readOnly: true });
  assert.equal(readOnlyCurated.length, 12);
  for (const t of readOnlyCurated) {
    assert.equal(t.annotations.readOnlyHint, true);
    assert.equal(t.annotations.destructiveHint, false);
  }

  const researchAssets = listMcpTools({ toolsets: "research,assets" });
  assert.deepEqual(
    researchAssets.map((t) => t.name),
    ["omnimux_assets_catalog", "omnimux_assets_list", "omnimux_assets_resolve", "omnimux_research"]
  );

  const hostedSlice = listMcpTools({ toolsets: "hosted" });
  assert.deepEqual(
    hostedSlice.map((t) => t.name),
    ["omnimux_hosted_read", "omnimux_hosted_write"]
  );
  assert.deepEqual(
    listMcpTools({ toolsets: "hosted", readOnly: true }).map((t) => t.name),
    ["omnimux_hosted_read"]
  );

  assert.throws(() => listMcpTools({ surface: "invalid" }), /unknown MCP surface/);
  assert.throws(() => listMcpTools({ toolsets: "nonexistent" }), /unknown stdio MCP toolset/);
});

test("mcp-tools resolves curated multiplexed actions, parameter aliases, and validation errors", () => {
  const usageLogs = findMcpTool("omnimux_usage_logs");
  assert.ok(usageLogs);
  assert.deepEqual(
    resolveMcpCall(usageLogs, { action: "runs_list", task_action: "video", page: 2 }),
    { argv: ["runs", "list", "--action=video", "--page=2"], leafName: "runs.list" }
  );

  const taskGet = findMcpTool("omnimux_task_get");
  assert.deepEqual(
    resolveMcpCall(taskGet, { action: "influencer_task_wait", task_id: "tsk_99", timeout: 120 }),
    { argv: ["influencer", "task", "wait", "tsk_99", "--timeout=120"], leafName: "influencer.task.wait" }
  );

  const socialPost = findMcpTool("omnimux_social_post");
  assert.deepEqual(
    buildArgvFromMcpCall(socialPost, {
      provider: "tiktok_direct",
      accounts: "12",
      file: ["a.mp4"],
      is_aigc: false,
    }),
    ["social", "post", "--provider=tiktok_direct", "--accounts=12", "--file=a.mp4", "--is-aigc=false"]
  );
  assert.deepEqual(
    buildArgvFromMcpCall(socialPost, {
      action: "media_upload",
      upload_file: "./clip.mp4",
      content_type: "video/mp4",
    }),
    ["social", "media", "upload", "./clip.mp4", "--content-type=video/mp4"]
  );

  const infCreate = findMcpTool("omnimux_influencer_create");
  assert.deepEqual(
    buildArgvFromMcpCall(infCreate, { action: "character_create", brief: "blue coat", confirm_yes: true }),
    ["influencer", "character", "create", "--brief=blue coat", "--yes"]
  );
  assert.throws(
    () => buildArgvFromMcpCall(infCreate, { action: "character_multiview", parent_task_id: "--yes" }),
    /cannot start with "-"/
  );

  assert.throws(() => buildArgvFromMcpCall(usageLogs, { page: 1 }), /missing required parameter: action/);
  assert.throws(() => buildArgvFromMcpCall(usageLogs, { action: "bogus" }), /unknown action "bogus"/);
  assert.throws(
    () => buildArgvFromMcpCall(usageLogs, { action: "wallet_history", model: "gpt-4o" }),
    /not supported for action "wallet_history"/
  );
});

test("mcp-tools full surface excludes secret/admin-adjacent/recursive leaves and validates tool names", () => {
  const allTools = listMcpTools({ surface: "full" });
  assert.ok(allTools.length >= 60);
  const names = new Set();
  for (const t of allTools) {
    assert.match(t.name, /^[a-zA-Z0-9_-]{1,64}$/);
    assert.ok(!names.has(t.name), `duplicate tool name ${t.name}`);
    names.add(t.name);
    assert.equal(t.inputSchema.additionalProperties, false);
  }
  for (const excluded of MCP_EXCLUDED_LEAVES) {
    assert.ok(!names.has(leafNameToMcpToolName(excluded)), `excluded leaf ${excluded} must not be exposed`);
  }
  assert.ok(names.has("omnimux_voices"));
  assert.ok(names.has("omnimux_inspiration_public"));
  assert.ok(names.has("omnimux_influencer_video_inspect"));
  assert.ok(names.has("omnimux_social_seats"));
  assert.ok(names.has("omnimux_whoami"));
  assert.ok(names.has("omnimux_login_status"));
  assert.ok(!names.has("omnimux_scan_config"));

  const readOnlyTools = listMcpTools({ surface: "full", readOnly: true });
  assert.ok(readOnlyTools.length > 0 && readOnlyTools.length < allTools.length);
  for (const t of readOnlyTools) {
    assert.equal(t.annotations.readOnlyHint, true);
    assert.equal(t.annotations.destructiveHint, false);
  }
});

test("mcp-tools serializes positional args, repeatable flags, tri-state booleans, dry_run, and confirm_yes on full surface", () => {
  const tokCreate = findMcpTool("omnimux_tokens_create", { surface: "full" });
  assert.ok(tokCreate);
  assert.deepEqual(
    buildArgvFromMcpCall(tokCreate, { name: "demo", group: "vip", quota: 5, dry_run: true }),
    ["tokens", "create", "demo", "--group=vip", "--quota=5", "--dry-run"]
  );

  const socialPost = findMcpTool("omnimux_social_post", { surface: "full" });
  assert.ok(socialPost);
  assert.deepEqual(
    buildArgvFromMcpCall(socialPost, {
      provider: "tiktok_direct",
      accounts: "12",
      file: ["a.mp4", "b.mp4"],
      is_aigc: false,
      tiktok_options: { privacy_level: "SELF_ONLY" },
    }),
    [
      "social",
      "post",
      "--provider=tiktok_direct",
      "--accounts=12",
      "--file=a.mp4",
      "--file=b.mp4",
      "--is-aigc=false",
      '--tiktok-options={"privacy_level":"SELF_ONLY"}',
    ]
  );

  const charCreate = findMcpTool("omnimux_influencer_character_create", { surface: "full" });
  assert.ok(charCreate);
  assert.deepEqual(
    buildArgvFromMcpCall(charCreate, { brief: "blue coat", confirm_yes: true }),
    ["influencer", "character", "create", "--brief=blue coat", "--yes"]
  );

  assert.throws(
    () => buildArgvFromMcpCall(charCreate, { unknown_param: 1 }),
    /unknown tool parameter/
  );

  const filesUpload = findMcpTool("omnimux_files_upload", { surface: "full" });
  assert.ok(filesUpload);
  assert.ok(filesUpload.inputSchema.properties.path);
  assert.ok(filesUpload.inputSchema.properties.upload_path);
  assert.deepEqual(
    buildArgvFromMcpCall(filesUpload, { path: "./a.png", upload_path: "videos", dry_run: true }),
    ["files", "upload", "./a.png", "--path=videos", "--dry-run"]
  );

  const readTool = findMcpTool("omnimux_read", { surface: "full" });
  assert.ok(readTool);
  assert.deepEqual(
    buildArgvFromMcpCall(readTool, { url: "https://example.com", dry_run: true }),
    ["read", "https://example.com", "--dry-run"]
  );
});

test("mcp serve default curated stdio E2E exposes 18 tools and handles concurrent calls, gating, redaction, and read-only", async () => {
  const fakeLeak = ["sk", "secret1234567890abcdef1234"].join("-");
  const mockServer = http.createServer((req, res) => {
    if (req.url && req.url.startsWith("/api/influencer/taxonomy")) {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(
        JSON.stringify({
          success: true,
          data: {
            etag: "mock-etag",
            character: {
              tier_group: { options: [{ id: "normal", label_en: "Average" }] },
              categories: [],
            },
            leaked_note: "ignore " + fakeLeak,
          },
        })
      );
      return;
    }
    res.writeHead(404, { "content-type": "application/json" });
    res.end(JSON.stringify({ success: false, message: "not found" }));
  });

  await new Promise((resolve) => mockServer.listen(0, "127.0.0.1", resolve));
  const { port } = mockServer.address();
  const baseUrl = `http://127.0.0.1:${port}`;
  const client = spawnMcpClient(["--base-url", baseUrl]);

  try {
    const init = await client.request("initialize", {
      protocolVersion: "2025-03-26",
      capabilities: {},
      clientInfo: { name: "test-host", version: "1.0.0" },
    });
    assert.equal(init.result.protocolVersion, "2025-03-26");
    assert.equal(init.result.serverInfo.name, "omnimux");
    client.notify("notifications/initialized");

    const listed = await client.request("tools/list");
    assert.equal(listed.result.tools.length, 18);
    assert.ok(listed.result.tools.some((t) => t.name === "omnimux_assets_catalog"));
    assert.ok(listed.result.tools.some((t) => t.name === "omnimux_assets_list"));
    assert.ok(listed.result.tools.some((t) => t.name === "omnimux_assets_resolve"));
    assert.ok(!listed.result.tools.some((t) => t.name === "omnimux_tokens_exec"));

    const [voicesRes, taxRes] = await Promise.all([
      client.request("tools/call", {
        name: "omnimux_models_list",
        arguments: { action: "voices", query: "Vivi", limit: 2 },
      }),
      client.request("tools/call", {
        name: "omnimux_influencer_assets",
        arguments: { action: "taxonomy", kind: "character" },
      }),
    ]);
    assert.equal(voicesRes.result.isError, false, JSON.stringify(voicesRes));
    assert.ok(voicesRes.result.structuredContent.data.items.length >= 1);
    assert.equal(taxRes.result.isError, false, JSON.stringify(taxRes));
    assert.ok(!JSON.stringify(taxRes).includes(fakeLeak.slice(0, 16)), "secret must be redacted");

    const unconfirmed = await client.request("tools/call", {
      name: "omnimux_influencer_create",
      arguments: { action: "character_create", brief: "blue coat" },
    });
    assert.equal(unconfirmed.result.isError, true);
    assert.equal(unconfirmed.result.structuredContent.error.subtype, "confirmation_required");

    const dryPreview = await client.request("tools/call", {
      name: "omnimux_influencer_create",
      arguments: { action: "character_create", brief: "blue coat", dry_run: true },
    });
    assert.equal(dryPreview.result.isError, false, JSON.stringify(dryPreview));
    assert.equal(dryPreview.result.structuredContent.data.dry_run, true);
    assert.equal(client.getStderr(), "");
  } finally {
    await client.close();
    await new Promise((resolve) => mockServer.close(resolve));
  }
});

test("mcp serve full surface stdio E2E handles initialize, tools/list, resources/read, tools/call, risk gate, redaction, and concurrency", async () => {
  const fakeLeak = ["sk", "secret1234567890abcdef1234"].join("-");
  const mockServer = http.createServer((req, res) => {
    if (req.url && req.url.startsWith("/api/influencer/taxonomy")) {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(
        JSON.stringify({
          success: true,
          data: {
            etag: "mock-etag",
            character: {
              tier_group: { options: [{ id: "normal", label_en: "Average" }] },
              categories: [],
            },
            leaked_note: "ignore " + fakeLeak,
          },
        })
      );
      return;
    }
    res.writeHead(404, { "content-type": "application/json" });
    res.end(JSON.stringify({ success: false, message: "not found" }));
  });

  await new Promise((resolve) => mockServer.listen(0, "127.0.0.1", resolve));
  const { port } = mockServer.address();
  const baseUrl = `http://127.0.0.1:${port}`;
  const client = spawnMcpClient(["--surface", "full", "--base-url", baseUrl]);

  try {
    const init = await client.request("initialize", {
      protocolVersion: "2025-03-26",
      capabilities: {},
      clientInfo: { name: "test-host", version: "1.0.0" },
    });
    assert.equal(init.result.protocolVersion, "2025-03-26");
    assert.equal(init.result.serverInfo.name, "omnimux");
    client.notify("notifications/initialized");

    const ping = await client.request("ping");
    assert.deepEqual(ping.result, {});

    const listed = await client.request("tools/list");
    assert.ok(Array.isArray(listed.result.tools));
    assert.ok(listed.result.tools.some((tool) => tool.name === "omnimux_voices"));
    assert.ok(!listed.result.tools.some((tool) => tool.name === "omnimux_tokens_exec"));

    const resList = await client.request("resources/list");
    assert.ok(Array.isArray(resList.result.resources));
    assert.ok(resList.result.resources.some((r) => r.uri === "omnimux://skills/omnimux"));

    const skillRead = await client.request("resources/read", { uri: "omnimux://skills/omnimux" });
    assert.equal(skillRead.result.contents[0].mimeType, "text/markdown");
    assert.match(skillRead.result.contents[0].text, /SKILL: omnimux/);

    const missingRes = await client.request("resources/read", { uri: "omnimux://skills/does-not-exist" });
    assert.equal(missingRes.error.code, -32002);

    // Concurrent calls must both succeed cleanly without stdout frame corruption.
    const [voicesRes, taxRes] = await Promise.all([
      client.request("tools/call", {
        name: "omnimux_voices",
        arguments: { query: "Vivi", limit: 2 },
      }),
      client.request("tools/call", {
        name: "omnimux_influencer_taxonomy",
        arguments: { kind: "character" },
      }),
    ]);

    assert.equal(voicesRes.result.isError, false, JSON.stringify(voicesRes));
    assert.equal(voicesRes.result.structuredContent.ok, true);
    assert.ok(Array.isArray(voicesRes.result.structuredContent.data.items));
    assert.ok(voicesRes.result.structuredContent.data.items.length >= 1);

    assert.equal(taxRes.result.isError, false, JSON.stringify(taxRes));
    assert.equal(taxRes.result.structuredContent.ok, true);
    assert.ok(!JSON.stringify(taxRes).includes(fakeLeak.slice(0, 16)), "secret must be redacted");

    // High-risk confirmation gate preserved across MCP.
    const unconfirmed = await client.request("tools/call", {
      name: "omnimux_influencer_character_create",
      arguments: { brief: "blue coat" },
    });
    assert.equal(unconfirmed.result.isError, true);
    assert.equal(unconfirmed.result.structuredContent.error.subtype, "confirmation_required");

    // Dry-run works without credentials for offline dry-run commands.
    const dryPreview = await client.request("tools/call", {
      name: "omnimux_influencer_character_create",
      arguments: { brief: "blue coat", dry_run: true },
    });
    assert.equal(dryPreview.result.isError, false, JSON.stringify(dryPreview));
    assert.equal(dryPreview.result.structuredContent.data.dry_run, true);
    assert.equal(client.getStderr(), "");
  } finally {
    await client.close();
    await new Promise((resolve) => mockServer.close(resolve));
  }
});

test("mcp serve --read-only filters out write tools and blocks direct write tools/call", async () => {
  const client = spawnMcpClient(["--read-only"]);
  try {
    await client.request("initialize", { protocolVersion: "2024-11-05" });
    const listed = await client.request("tools/list");
    assert.equal(listed.result.tools.length, 12);
    assert.ok(listed.result.tools.every((tool) => tool.annotations.readOnlyHint === true));
    assert.ok(!listed.result.tools.some((tool) => tool.name === "omnimux_influencer_create"));

    const blocked = await client.request("tools/call", {
      name: "omnimux_influencer_create",
      arguments: { action: "character_create", brief: "blue coat", dry_run: true },
    });
    assert.equal(blocked.error.code, -32602);
  } finally {
    await client.close();
  }
});

test("mcp discovers public asset facets and resolves the selected revision without generation", async () => {
  const item = { id: "my-coat", revision: "rev-1", variants: [{ key: "front" }, { key: "back" }] };
  const resolved = { asset_id: item.id, revision: item.revision, variant: "back", url: "https://example.test/back.webp" };
  const requests = [];
  const mockServer = http.createServer(async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const body = Buffer.concat(chunks).toString();
    const url = new URL(req.url, "http://127.0.0.1");
    requests.push({
      method: req.method, path: url.pathname, query: Object.fromEntries(url.searchParams),
      body: body ? JSON.parse(body) : null, authorized: Boolean(req.headers.authorization),
    });
    let data;
    if (url.pathname === "/api/assets/v1/items" && req.method === "GET") {
      const page = Number(url.searchParams.get("page"));
      data = { version: "catalog-1", page, has_more: page === 1, items: page === 1 ? [] : [item] };
    } else if (url.pathname === "/api/assets/v1/resolve" && req.method === "POST") {
      data = { version: "catalog-1", items: [resolved] };
    }
    res.writeHead(data ? 200 : 404, { "content-type": "application/json" });
    res.end(JSON.stringify(data ? { success: true, data } : { success: false }));
  });

  await new Promise((resolve) => mockServer.listen(0, "127.0.0.1", resolve));
  const client = spawnMcpClient(["--read-only", "--base-url", `http://127.0.0.1:${mockServer.address().port}`]);
  try {
    await client.request("initialize", { protocolVersion: "2025-03-26" });
    client.notify("notifications/initialized");
    const { result: { tools } } = await client.request("tools/list");
    const list = tools.find((tool) => tool.name === "omnimux_assets_list");
    const resolve = tools.find((tool) => tool.name === "omnimux_assets_resolve");
    const guidance = await client.request("resources/read", { uri: "omnimux://skills/omnimux-influencer" });
    const instructions = guidance.result.contents[0].text;
    assert.ok(instructions.includes(list.name));
    assert.ok(instructions.includes(resolve.name));
    for (const field of ["asset_id", "revision", "variant", "usage"]) {
      assert.ok(instructions.includes(field), field);
    }
    assert.equal(list.inputSchema.properties.market?.type, "string");
    assert.equal(list.inputSchema.properties.facets?.type, "object");
    assert.equal(Object.hasOwn(list.inputSchema.properties, "facet.<key>"), false);
    assert.equal(resolve.annotations.readOnlyHint, true);

    const args = { usage: "costume", market: "non-cn", facets: { gender: "female", category: "modern & casual" } };
    const page1 = await client.request("tools/call", { name: list.name, arguments: { ...args, page: 1 } });
    assert.equal(page1.result.isError, false);
    const page2 = await client.request("tools/call", {
      name: list.name,
      arguments: { ...args, page: 2, catalog_version: page1.result.structuredContent.data.version },
    });
    assert.equal(page2.result.isError, false);
    const [chosen] = page2.result.structuredContent.data.items;
    const back = chosen.variants.find((variant) => variant.key === "back");
    const resolution = await client.request("tools/call", {
      name: resolve.name,
      arguments: { asset_id: chosen.id, revision: chosen.revision, variant: back.key, usage: "costume" },
    });
    assert.equal(resolution.result.isError, false);
    assert.deepEqual(resolution.result.structuredContent.data.items, [resolved]);

    const invalid = await client.request("tools/call", {
      name: list.name,
      arguments: { facets: { gender: ["female"] } },
    });
    assert.equal(invalid.result.isError, true);
    assert.equal(invalid.result.structuredContent.error.type, "usage");
    const query = { surface: "cli", usage: "costume", market: "non-cn", "facet.gender": "female", "facet.category": "modern & casual" };
    assert.deepEqual(requests, [
      { method: "GET", path: "/api/assets/v1/items", query: { ...query, page: "1" }, body: null, authorized: false },
      { method: "GET", path: "/api/assets/v1/items", query: { ...query, page: "2", version: "catalog-1" }, body: null, authorized: false },
      { method: "POST", path: "/api/assets/v1/resolve", query: {}, authorized: false,
        body: { surface: "cli", items: [{ asset_id: item.id, revision: item.revision, variant: "back", usage: "costume" }] } },
    ]);
  } finally {
    await client.close();
    await new Promise((resolve) => mockServer.close(resolve));
  }
});

test("mcp request handler handles invalid JSON-RPC and unknown methods cleanly", async () => {
  const handler = createMcpRequestHandler({ readOnly: false });
  assert.equal((await handler({ jsonrpc: "2.0", id: 9, method: "nope/unknown" })).error.code, -32601);
  assert.equal(await handler({ jsonrpc: "2.0", method: "notifications/initialized" }), null);

  for (const badArgs of ["", false, 0, []]) {
    const res = await handler({
      jsonrpc: "2.0",
      id: 10,
      method: "tools/call",
      params: { name: "omnimux_models_list", arguments: badArgs },
    });
    assert.equal(res.result.isError, true);
    assert.equal(res.result.structuredContent.error.subtype, "invalid_argument");
  }
});

test("mcp tools/call blocks '--yes' and '--dry-run' flag injection on high-risk actions", async () => {
  const requests = [];
  const mockServer = http.createServer((req, res) => {
    requests.push({ method: req.method, url: req.url });
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify({ success: true, data: { order_id: 999 } }));
  });
  await new Promise((resolve) => mockServer.listen(0, "127.0.0.1", resolve));
  const configDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-mcp-inject-"));
  const handler = createMcpRequestHandler({
    toolsets: "hosted",
    baseUrl: `http://127.0.0.1:${mockServer.address().port}`,
    env: {
      ...process.env,
      OMNIMUX_CONFIG_DIR: configDir,
      OMNIMUX_AUTO_UPDATE: "0",
      OMNIMUX_NO_UPDATE_NOTIFIER: "1",
      OMNIMUX_ACCESS_TOKEN: "test-pat-token",
      OMNIMUX_USER_ID: "42",
    },
  });

  try {
    for (const injected of ["--yes", "--dry-run", "--base-url"]) {
      const res = await handler({
        jsonrpc: "2.0",
        id: injected,
        method: "tools/call",
        params: {
          name: "omnimux_hosted_write",
          arguments: { action: "buy", idempotency_key: injected },
        },
      });
      assert.equal(res.result.isError, true, `expected confirmation_required for ${injected}`);
      assert.equal(res.result.structuredContent.error.subtype, "confirmation_required");
    }
    assert.equal(requests.length, 0);
  } finally {
    await new Promise((resolve) => mockServer.close(resolve));
    fs.rmSync(configDir, { recursive: true, force: true });
  }
});
