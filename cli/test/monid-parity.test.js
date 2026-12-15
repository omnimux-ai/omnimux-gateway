/**
 * End-to-end tests for discover, inspect, read, run, files, runs, whoami,
 * wallet, config default_token_id, and Instagram research support.
 */

const { test } = require("node:test");
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const http = require("node:http");
const path = require("node:path");
const fs = require("node:fs");
const os = require("node:os");

const BIN = path.join(__dirname, "..", "src", "bin.js");
const RUNTIME = process.execPath;

const NEW_LEAVES = [
  "doctor",
  "skill",
  "skill.status",
  "skill.install",
  "skill.update",
  "skill.uninstall",
  "skill.read",
  "social.status",
  "social.accounts",
  "social.connect",
  "social.disconnect",
  "social.creator-info",
  "social.media.upload",
  "social.post",
  "social.post-status",
  "inspiration",
  "inspiration.categories",
  "inspiration.get",
  "inspiration.publish",
  "inspiration.share",
  "discover",
  "inspect",
  "read",
  "run",
  "files.quota",
  "files.upload",
  "files.upload-url",
  "runs.list",
  "runs.get",
  "runs.artifacts",
  "runs.usage",
  "whoami",
  "wallet.info",
  "wallet.history",
  "wallet.subscriptions",
  "wallet.plans",
  "wallet.redeem",
  "wallet.topup",
];

function makeFakeSkKey(suffix = "mock0000111122223333") {
  return ["sk", "mock", suffix].join("-");
}

function startMockGateway(handler) {
  return new Promise((resolve, reject) => {
    const requests = [];
    const server = http.createServer((req, res) => {
      const chunks = [];
      req.on("data", (c) => chunks.push(c));
      req.on("end", () => {
        const rawBuf = Buffer.concat(chunks);
        const rawBody = rawBuf.toString("utf8");
        let body = null;
        try {
          body = rawBody ? JSON.parse(rawBody) : null;
        } catch {
          body = rawBody;
        }
        requests.push({
          method: req.method,
          url: req.url,
          headers: req.headers,
          body,
          rawBuf,
        });
        handler({ method: req.method, url: req.url, headers: req.headers, body, rawBuf }, res);
      });
    });
    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({
        baseUrl: `http://127.0.0.1:${addr.port}`,
        requests,
        close: () =>
          new Promise((r) => {
            server.closeAllConnections?.();
            server.close(() => r());
          }),
      });
    });
  });
}

function jsonReply(res, status, payload, extraHeaders = {}) {
  res.writeHead(status, { "Content-Type": "application/json", ...extraHeaders });
  res.end(JSON.stringify(payload));
}

function runCli(args, env = {}, timeoutMs = 15000, configDirOverride = null) {
  const ownDir = !configDirOverride;
  const configDir = configDirOverride || fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-parity-cli-"));
  return new Promise((resolve, reject) => {
    const child = spawn(RUNTIME, [BIN, ...args], {
      cwd: path.join(__dirname, ".."),
      env: {
        ...process.env,
        OMNIMUX_CONFIG_DIR: configDir,
        OMNIMUX_AUTO_UPDATE: "0",
        OMNIMUX_ACCESS_TOKEN: "mock-pat-token-12345",
        OMNIMUX_USER_ID: "42",
        OMNIMUX_BASE_URL: "",
        OMNIMUX_API_KEY: "",
        OMNIMUX_DEFAULT_TOKEN_ID: "",
        ...env,
      },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (c) => {
      stdout += c;
    });
    child.stderr.on("data", (c) => {
      stderr += c;
    });
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      if (ownDir) fs.rmSync(configDir, { recursive: true, force: true });
      reject(new Error(`CLI timed out for args: ${args.join(" ")}`));
    }, timeoutMs);
    child.once("error", (err) => {
      clearTimeout(timer);
      if (ownDir) fs.rmSync(configDir, { recursive: true, force: true });
      reject(err);
    });
    child.once("close", (status, signal) => {
      clearTimeout(timer);
      if (ownDir) fs.rmSync(configDir, { recursive: true, force: true });
      resolve({ status, signal, stdout, stderr });
    });
  });
}

test("omnimux schema registers all new leaves and Instagram research support", { timeout: 20000 }, async () => {
  const full = await runCli(["schema"]);
  assert.equal(full.status, 0, full.stderr);
  const fullEnv = JSON.parse(full.stdout);
  assert.equal(fullEnv.ok, true);
  const names = new Set(fullEnv.data.commands.map((c) => c.name));
  for (const leaf of NEW_LEAVES) {
    assert.ok(names.has(leaf), `missing schema leaf ${leaf}`);
    const single = await runCli(["schema", leaf]);
    assert.equal(single.status, 0, `schema ${leaf}: ${single.stderr}`);
    const sEnv = JSON.parse(single.stdout);
    assert.equal(sEnv.data.command.name, leaf);
  }
  const searchSchema = JSON.parse((await runCli(["schema", "research.search"])).stdout);
  const searchPlat = searchSchema.data.command.flags.find((f) => f.name === "platform");
  assert.ok(searchPlat.description.includes("ig"));
  const channelSchema = JSON.parse((await runCli(["schema", "research.channel"])).stdout);
  const channelPlat = channelSchema.data.command.flags.find((f) => f.name === "platform");
  assert.ok(channelPlat.description.includes("ig"));

  const skillReadSchema = JSON.parse((await runCli(["schema", "skill.read"])).stdout);
  assert.equal(skillReadSchema.data.command.args[0].name, "skill_id");
  const skillUpSchema = JSON.parse((await runCli(["schema", "skill.update"])).stdout);
  assert.ok(skillUpSchema.data.command.flags.some((f) => f.name === "mode"));
  assert.ok(skillUpSchema.data.command.flags.some((f) => f.name === "only"));
  const socialPostSchema = JSON.parse((await runCli(["schema", "social.post"])).stdout);
  assert.ok(socialPostSchema.data.command.flags.some((f) => f.name === "content-type"));
});

test("discover merges models + health + CLI leaves and hides outage unless -u is passed", async () => {
  const gw = await startMockGateway((req, res) => {
    if (req.url === "/api/pricing") {
      jsonReply(res, 200, {
        success: true,
        data: [
          { model_name: "jina-reader-v1", tags: "data,reader", enable_groups: ["auto"], quota_type: 1, model_price: 0.002 },
          { model_name: "tiktok-search", tags: "social-data", enable_groups: ["default"], quota_type: 1, model_price: 0.01 },
          { model_name: "broken-tiktok-model", tags: "social-data", enable_groups: ["default"], quota_type: 1, model_price: 0.05 },
        ],
      });
      return;
    }
    if (req.url === "/api/perf-metrics/summary") {
      jsonReply(res, 200, {
        success: true,
        data: {
          models: [
            { model_name: "tiktok-search", success_rate: 99, avg_latency_ms: 420, recent_success_series: [{ success_rate: 100 }] },
            { model_name: "broken-tiktok-model", success_rate: 0, avg_latency_ms: 9000, recent_success_series: [{ success_rate: 0 }] },
          ],
        },
      });
      return;
    }
    if (req.url === "/api/user/models") {
      jsonReply(res, 200, { success: true, data: ["jina-reader-v1", "tiktok-search", "extra-reader-beta"] });
      return;
    }
    jsonReply(res, 404, { success: false, message: "not found" });
  });

  try {
    const defRes = await runCli(["discover", "-q", "tiktok", "--base-url", gw.baseUrl]);
    assert.equal(defRes.status, 0, defRes.stderr);
    const defEnv = JSON.parse(defRes.stdout);
    assert.equal(defEnv.meta.command, "discover");
    const ids = defEnv.data.items.map((x) => x.id);
    assert.ok(ids.includes("tiktok-search"));
    assert.equal(ids.includes("broken-tiktok-model"), false, "outage model should be filtered out by default");

    const withOutage = await runCli(["discover", "-q", "tiktok", "-u", "--models-only", "--base-url", gw.baseUrl]);
    assert.equal(withOutage.status, 0, withOutage.stderr);
    const outEnv = JSON.parse(withOutage.stdout);
    const outIds = outEnv.data.items.map((x) => x.id);
    assert.ok(outIds.includes("broken-tiktok-model"));
    assert.equal(outEnv.data.items.find((x) => x.id === "broken-tiktok-model").health.status, "outage");

    const dataFam = await runCli(["discover", "--family=data", "--models-only", "--base-url", gw.baseUrl]);
    assert.equal(dataFam.status, 0, dataFam.stderr);
    const famIds = JSON.parse(dataFam.stdout).data.items.map((x) => x.id);
    assert.ok(famIds.includes("extra-reader-beta"));
  } finally {
    await gw.close();
  }
});

test("inspect combines contract, pricing, and perf health", async () => {
  const gw = await startMockGateway((req, res) => {
    if (req.url === "/api/model_contract/jina-reader-v1") {
      jsonReply(res, 200, {
        success: true,
        data: {
          contract: {
            model_id: "jina-reader-v1",
            display_name: "Jina Reader v1",
            family: "data",
            execution_status: "ready",
            endpoints: [{ method: "POST", path: "/v1/reader" }],
          },
        },
      });
      return;
    }
    if (req.url === "/api/pricing") {
      jsonReply(res, 200, {
        success: true,
        data: [{ model_name: "jina-reader-v1", enable_groups: ["data-reader", "auto"], quota_type: 1, model_price: 0.002 }],
      });
      return;
    }
    if (req.url === "/api/perf-metrics/summary") {
      jsonReply(res, 200, {
        success: true,
        data: { models: [{ model_name: "jina-reader-v1", success_rate: 98.5, avg_latency_ms: 510 }] },
      });
      return;
    }
    jsonReply(res, 404, { success: false });
  });

  try {
    const r = await runCli(["inspect", "jina-reader-v1", "--base-url", gw.baseUrl]);
    assert.equal(r.status, 0, r.stderr);
    const env = JSON.parse(r.stdout);
    assert.equal(env.meta.command, "inspect");
    assert.equal(env.data.model_id, "jina-reader-v1");
    assert.equal(env.data.family, "data");
    assert.equal(env.data.health.status, "healthy");
    assert.deepEqual(env.data.groups, ["data-reader", "auto"]);
    assert.ok(env.data.examples.some((e) => e.includes("omnimux read")));
  } finally {
    await gw.close();
  }
});

test("read validates --dry-run offline and calls /v1/reader without leaking sk- key", async () => {
  const tmpOut = path.join(os.tmpdir(), `omnimux-read-${Date.now()}.md`);
  const fakeKey = makeFakeSkKey("reader99887766");
  const gw = await startMockGateway((req, res) => {
    if (req.url.startsWith("/api/token/?")) {
      jsonReply(res, 200, {
        success: true,
        data: { items: [{ id: 48, group: "auto", status: 1, unlimited_quota: true }] },
      });
      return;
    }
    if (req.url === "/api/token/48/key") {
      jsonReply(res, 200, { success: true, data: { key: fakeKey } });
      return;
    }
    if (req.url === "/v1/reader") {
      jsonReply(res, 200, { code: 200, data: { title: "Example", content: `# Example\nkey=${fakeKey}` } }, { "x-request-id": "req-reader-1" });
      return;
    }
    jsonReply(res, 404, { success: false });
  });

  try {
    const dry = await runCli(["read", "https://example.com", "--dry-run", "--no-cache", "--base-url", gw.baseUrl]);
    assert.equal(dry.status, 0, dry.stderr);
    assert.equal(gw.requests.length, 0, "--dry-run must perform zero HTTP calls");
    const dryEnv = JSON.parse(dry.stdout);
    assert.equal(dryEnv.meta.command, "read");
    assert.equal(dryEnv.data.dry_run, true);
    assert.equal(dryEnv.data.body.no_cache, true);

    const live = await runCli([
      "read",
      "https://example.com",
      "--format=markdown",
      "--with-links-summary",
      "-o",
      tmpOut,
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(live.status, 0, live.stderr);
    assert.equal(live.stdout.includes(fakeKey), false, "stdout leaked API key");
    assert.equal(live.stderr.includes(fakeKey), false, "stderr leaked API key");
    const env = JSON.parse(live.stdout);
    assert.equal(env.data.request_id, "req-reader-1");
    assert.equal(env.data.saved_to, tmpOut);
    const written = fs.readFileSync(tmpOut, "utf8");
    assert.equal(written.includes(fakeKey), false, "output file leaked API key");
    const readerReq = gw.requests.find((r) => r.url === "/v1/reader");
    assert.ok(readerReq, "expected /v1/reader request");
    assert.equal(readerReq.headers.authorization, `Bearer ${fakeKey}`);
  } finally {
    fs.rmSync(tmpOut, { force: true });
    await gw.close();
  }
});

test("run supports offline data-family shaping, --wait task polling, binary audio -o, and redaction", { timeout: 20000 }, async () => {
  const tmpMp3 = path.join(os.tmpdir(), `omnimux-run-${Date.now()}.mp3`);
  const fakeKey = makeFakeSkKey("run776655443322");
  let pollCount = 0;

  const gw = await startMockGateway((req, res) => {
    if (req.url === "/api/token/48/key") {
      jsonReply(res, 200, { success: true, data: { key: fakeKey } });
      return;
    }
    if (req.url === "/api/model_contract/wan-3.0") {
      jsonReply(res, 200, {
        success: true,
        data: {
          contract: { model_id: "wan-3.0", family: "video" },
          effective_video: { resolutions: ["720p"] },
        },
      });
      return;
    }
    if (req.url === "/v1/video/generations") {
      jsonReply(res, 200, { task_id: "task_abc_123", status: "SUBMITTED" });
      return;
    }
    if (req.url === "/v1/tasks/task_abc_123") {
      pollCount++;
      jsonReply(res, 200, { task_id: "task_abc_123", status: pollCount >= 2 ? "SUCCESS" : "IN_PROGRESS" });
      return;
    }
    if (req.url === "/v1/tasks/task_abc_123/artifacts") {
      jsonReply(res, 200, { data: [{ kind: "video", url: "https://cdn.example.com/out.mp4" }] });
      return;
    }
    if (req.url === "/api/model_contract/tts-1") {
      jsonReply(res, 404, { success: false });
      return;
    }
    if (req.url === "/v1/audio/speech") {
      res.writeHead(200, { "Content-Type": "audio/mpeg", "x-request-id": "req-audio-1" });
      res.end(Buffer.from([0x49, 0x44, 0x33, 0x03]));
      return;
    }
    jsonReply(res, 404, { success: false });
  });

  try {
    // 1. Offline dry-run for data-family chat wrapper model -> zero HTTP calls
    const dry = await runCli([
      "run",
      "tiktok-shop-search",
      "-i",
      '{"query":"laptop stand"}',
      "--dry-run",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(dry.status, 0, dry.stderr);
    assert.equal(gw.requests.length, 0);
    const dryEnv = JSON.parse(dry.stdout);
    assert.equal(dryEnv.meta.command, "run");
    assert.equal(dryEnv.data.endpoint, "/v1/chat/completions");
    assert.equal(dryEnv.data.body.messages[0].role, "user");
    assert.ok(dryEnv.data.body.messages[0].content.includes("laptop stand"));

    // 2. Async video job with --wait using OMNIMUX_DEFAULT_TOKEN_ID=48
    const vid = await runCli(
      ["run", "wan-3.0", "--prompt", "a sunset beach", "-w", "5", "--base-url", gw.baseUrl],
      { OMNIMUX_DEFAULT_TOKEN_ID: "48" },
    );
    assert.equal(vid.status, 0, vid.stderr);
    assert.equal(vid.stdout.includes(fakeKey), false);
    const vidEnv = JSON.parse(vid.stdout);
    assert.equal(vidEnv.data.task_id, "task_abc_123");
    assert.equal(vidEnv.data.status, "SUCCESS");
    assert.equal(vidEnv.data.artifacts.data[0].kind, "video");

    // 3. Binary audio download to -o without corrupting JSON envelope
    const aud = await runCli(
      ["run", "tts-1", "--prompt", "hello", "-o", tmpMp3, "--token-id=48", "--base-url", gw.baseUrl],
    );
    assert.equal(aud.status, 0, aud.stderr);
    const audEnv = JSON.parse(aud.stdout);
    assert.equal(audEnv.data.binary, true);
    assert.equal(audEnv.data.bytes, 4);
    assert.equal(audEnv.data.saved_to, tmpMp3);
    assert.deepEqual([...fs.readFileSync(tmpMp3)], [0x49, 0x44, 0x33, 0x03]);
    const vidReq = gw.requests.find((r) => r.url === "/v1/video/generations");
    assert.ok(vidReq, "expected /v1/video/generations request");
    assert.equal(vidReq.headers.authorization, `Bearer ${fakeKey}`);
  } finally {
    fs.rmSync(tmpMp3, { force: true });
    await gw.close();
  }
});

test("files, runs, whoami, wallet, config default_token_id, and research ig end-to-end", { timeout: 20000 }, async () => {
  const cfgDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-cfg-default-tok-"));
  const sampleFile = path.join(os.tmpdir(), `omnimux-up-${Date.now()}.txt`);
  fs.writeFileSync(sampleFile, "hello omnimux", "utf8");

  const gw = await startMockGateway((req, res) => {
    if (req.url === "/api/v1/files/quota") {
      jsonReply(res, 200, { success: true, data: { used_files: 1, max_files: 2000 } });
      return;
    }
    if (req.url === "/api/v1/files/upload/url") {
      jsonReply(res, 200, { success: true, data: { file_id: 99, url: req.body.file_url } });
      return;
    }
    if (req.url.startsWith("/api/task/self")) {
      jsonReply(res, 200, { success: true, data: { items: [{ task_id: "t1", status: "SUCCESS" }], total: 1 } });
      return;
    }
    if (req.url.startsWith("/api/log/self/stat")) {
      jsonReply(res, 200, { success: true, data: { quota: 250000 } });
      return;
    }
    if (req.url.startsWith("/api/log/self")) {
      jsonReply(res, 200, { success: true, data: { items: [{ model_name: "jina-reader-v1", quota: 1000 }] } });
      return;
    }
    if (req.url === "/api/user/self") {
      jsonReply(res, 200, { success: true, data: { id: 42, username: "demo", group: "default", quota: 5000000 } });
      return;
    }
    if (req.url === "/api/user/self/groups") {
      jsonReply(res, 200, { success: true, data: { default: { desc: "default" } } });
      return;
    }
    if (req.url === "/api/user/topup/info") {
      jsonReply(res, 200, { success: true, data: { enable_stripe_topup: true, min_topup: 5 } });
      return;
    }
    if (req.url === "/api/user/topup/self?p=1&page_size=20") {
      jsonReply(res, 200, { success: true, data: { items: [{ trade_no: "ORD-1", amount: 10 }] } });
      return;
    }
    if (req.url === "/api/subscription/self") {
      jsonReply(res, 200, { success: true, data: { subscriptions: [] } });
      return;
    }
    if (req.url === "/api/subscription/plans") {
      jsonReply(res, 200, { success: true, data: [{ id: 1, name: "Pro" }] });
      return;
    }
    if (req.url === "/api/user/topup") {
      jsonReply(res, 200, { success: true, data: 500000 });
      return;
    }
    if (req.url === "/api/user/stripe/pay") {
      jsonReply(res, 200, { success: true, data: { pay_link: "https://checkout.stripe.com/pay/mock_1", order_id: "ORD-2" } });
      return;
    }
    if (req.url === "/api/research/v1/search" || req.url === "/api/research/v1/channel") {
      jsonReply(res, 200, { success: true, data: { platform: req.body.platform, items: [] } });
      return;
    }
    jsonReply(res, 404, { success: false, url: req.url });
  });

  try {
    // config default_token_id
    const setTok = await runCli(["config", "set", "default_token_id", "48"], {}, 15000, cfgDir);
    assert.equal(setTok.status, 0, setTok.stderr);
    const who = await runCli(["whoami", "--base-url", gw.baseUrl], {}, 15000, cfgDir);
    assert.equal(who.status, 0, who.stderr);
    const whoEnv = JSON.parse(who.stdout);
    assert.equal(whoEnv.meta.command, "whoami");
    assert.equal(whoEnv.data.username, "demo");
    assert.equal(whoEnv.data.quota_usd, 10);
    assert.equal(whoEnv.data.default_token_id, 48);

    // files quota + dry-run upload + upload-url
    assert.equal(JSON.parse((await runCli(["files", "quota", "--base-url", gw.baseUrl])).stdout).data.max_files, 2000);
    const upDry = await runCli(["files", "upload", sampleFile, "--dry-run", "--base-url", gw.baseUrl]);
    assert.equal(JSON.parse(upDry.stdout).meta.command, "files.upload");
    assert.equal(JSON.parse(upDry.stdout).data.dry_run, true);
    const upUrl = await runCli(["files", "upload-url", "https://example.com/a.png", "--base-url", gw.baseUrl]);
    assert.equal(JSON.parse(upUrl.stdout).data.file_id, 99);

    // runs list + runs usage
    assert.equal(JSON.parse((await runCli(["runs", "list", "--base-url", gw.baseUrl])).stdout).data.items[0].task_id, "t1");
    const usage = JSON.parse((await runCli(["runs", "usage", "--base-url", gw.baseUrl])).stdout);
    assert.equal(usage.meta.command, "runs.usage");
    assert.equal(usage.data.stats.quota_usd, 0.5);

    // wallet info, history, subscriptions, plans, redeem dry-run & live, topup dry-run & live
    assert.equal(JSON.parse((await runCli(["wallet", "info", "--base-url", gw.baseUrl])).stdout).data.enable_stripe_topup, true);
    assert.equal(JSON.parse((await runCli(["wallet", "history", "--base-url", gw.baseUrl])).stdout).data.items[0].trade_no, "ORD-1");
    assert.deepEqual(JSON.parse((await runCli(["wallet", "subscriptions", "--base-url", gw.baseUrl])).stdout).data.subscriptions, []);
    assert.equal(JSON.parse((await runCli(["wallet", "plans", "--base-url", gw.baseUrl])).stdout).data[0].name, "Pro");
    const redDry = JSON.parse((await runCli(["wallet", "redeem", "VOUCHER123", "--dry-run", "--base-url", gw.baseUrl])).stdout);
    assert.equal(redDry.meta.command, "wallet.redeem");
    assert.equal(redDry.data.dry_run, true);
    const topDry = JSON.parse((await runCli(["wallet", "topup", "--amount=10", "--dry-run", "--no-open", "--base-url", gw.baseUrl])).stdout);
    assert.equal(topDry.data.dry_run, true);
    const topLive = JSON.parse((await runCli(["wallet", "topup", "--amount=10", "--no-open", "--base-url", gw.baseUrl])).stdout);
    assert.equal(topLive.data.method, "stripe");
    assert.equal(topLive.data.checkout_url, "https://checkout.stripe.com/pay/mock_1");
    assert.equal(topLive.data.browser_opened, false);

    // research ig
    const igSearch = JSON.parse((await runCli(["research", "search", "--platform=ig", "--query=ai", "--base-url", gw.baseUrl])).stdout);
    assert.equal(igSearch.data.platform, "ig");
    const igChan = JSON.parse((await runCli(["research", "channel", "--platform=ig", "--handle=zuck", "--base-url", gw.baseUrl])).stdout);
    assert.equal(igChan.data.platform, "ig");
  } finally {
    fs.rmSync(sampleFile, { force: true });
    fs.rmSync(cfgDir, { recursive: true, force: true });
    await gw.close();
  }
});

test("regressions: wallet openUrl & paymentError, relay JSON credential redaction, run video/sora routes, token id > 0, runs --wait positional", { timeout: 20000 }, async () => {
  const { resolveContractEndpoint, inferEndpointOffline } = require("../src/commands/run");
  assert.equal(inferEndpointOffline("wan-3.0"), "/v1/video/generations");
  assert.equal(inferEndpointOffline("seedance-2-5"), "/v1/video/generations");
  assert.equal(inferEndpointOffline("sora-2"), "/v1/videos");
  assert.equal(inferEndpointOffline("suno_music"), "/suno/submit/music");
  assert.equal(resolveContractEndpoint("wan-3.0", { contract: { model_id: "wan-3.0", family: "video" }, effective_video: { modes: ["t2v"] } }), "/v1/video/generations");
  assert.equal(resolveContractEndpoint("sora-2", { contract: { model_id: "sora-2", gateway_protocol: "openai_video" } }), "/v1/videos");
  assert.equal(resolveContractEndpoint("gpt-image-2.6", { contract: { model_id: "gpt-image-2.6", operations: [{ gateway_protocol: "openai_image" }] } }), "/v1/images/generations");

  // default_token_id rejects 0
  const zeroTok = await runCli(["config", "set", "default_token_id", "0"]);
  assert.equal(zeroTok.status, 3);

  const fakeBinDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-open-stub-"));
  for (const binName of ["open", "xdg-open"]) {
    const p = path.join(fakeBinDir, binName);
    fs.writeFileSync(p, "#!/bin/sh\nexit 0\n", { mode: 0o755 });
  }

  let topupMode = "ok";
  const fakeKey = makeFakeSkKey("reg1122334455");
  const gw = await startMockGateway((req, res) => {
    if (req.url === "/api/token/48/key") {
      jsonReply(res, 200, { success: true, data: { key: fakeKey } });
      return;
    }
    if (req.url === "/v1/reader") {
      jsonReply(res, 200, { code: 200, data: { title: "Cred test", url: "https://user:pass123@example.com/path" } });
      return;
    }
    if (req.url === "/v1/tasks/12345") {
      jsonReply(res, 200, { task_id: "12345", status: "SUCCESS" });
      return;
    }
    if (req.url === "/api/user/topup/info") {
      jsonReply(res, 200, { success: true, data: { enable_stripe_topup: true } });
      return;
    }
    if (req.url === "/api/user/stripe/pay") {
      if (topupMode === "payment_error") {
        jsonReply(res, 200, { message: "error", data: "Top-up amount cannot be less than 5" });
        return;
      }
      jsonReply(res, 200, { success: true, data: { pay_link: "https://checkout.stripe.com/pay/stub_ok" } });
      return;
    }
    if (req.url === "/api/user/topup") {
      jsonReply(res, 403, { success: false, code: "ACCESS_TOKEN_SCOPE_DENIED", message: "access token scope wallet:write required" });
      return;
    }
    jsonReply(res, 404, { success: false });
  });

  try {
    // 1. wan-3.0 --dry-run uses /v1/video/generations
    const wanDry = await runCli(["run", "wan-3.0", "--prompt", "test", "--dry-run"]);
    assert.equal(wanDry.status, 0, wanDry.stderr);
    assert.equal(JSON.parse(wanDry.stdout).data.endpoint, "/v1/video/generations");

    // 2. relayRequest sanitizeDeep handles user:pass@host cleanly without SyntaxError
    const readCred = await runCli([
      "read",
      "https://example.com",
      "--format=json",
      "--token-id=48",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(readCred.status, 0, readCred.stderr);
    const readEnv = JSON.parse(readCred.stdout);
    assert.equal(readEnv.data.content.data.url.includes("pass123"), false);
    assert.equal(readEnv.data.content.data.title, "Cred test");

    // 3. runs get --wait 12345 preserves numeric task_id
    const runsNumeric = await runCli(["runs", "get", "--wait", "12345", "--token-id=48", "--base-url", gw.baseUrl]);
    assert.equal(runsNumeric.status, 0, runsNumeric.stderr);
    assert.equal(JSON.parse(runsNumeric.stdout).data.task_id, "12345");

    // 4. wallet topup WITHOUT --no-open invokes openUrl without crashing
    const topOpen = await runCli(
      ["wallet", "topup", "--amount=10", "--base-url", gw.baseUrl],
      { PATH: `${fakeBinDir}:${process.env.PATH || ""}` },
    );
    assert.equal(topOpen.status, 0, topOpen.stderr);
    const topOpenEnv = JSON.parse(topOpen.stdout);
    assert.equal(topOpenEnv.data.checkout_url, "https://checkout.stripe.com/pay/stub_ok");
    if (process.platform === "darwin" || process.platform === "linux") {
      assert.equal(topOpenEnv.data.browser_opened, true);
    }

    // 5. wallet topup propagates HTTP 200 paymentError as exit 1 payment_rejected
    topupMode = "payment_error";
    const topErr = await runCli(["wallet", "topup", "--amount=10", "--no-open", "--base-url", gw.baseUrl]);
    assert.equal(topErr.status, 1);
    const topErrEnv = JSON.parse(topErr.stderr);
    assert.equal(topErrEnv.ok, false);
    assert.equal(topErrEnv.error.subtype, "payment_rejected");

    // 6. wallet redeem 403 scope_required mentions wallet:write hint
    const redScope = await runCli(["wallet", "redeem", "ABC", "--base-url", gw.baseUrl]);
    assert.equal(redScope.status, 2);
    const redErrEnv = JSON.parse(redScope.stderr);
    assert.ok(redErrEnv.error.hint.includes("wallet:write"));
  } finally {
    fs.rmSync(fakeBinDir, { recursive: true, force: true });
    await gw.close();
  }
});

test("doctor diagnoses offline, gateway auth, and accidental sk- key without leaking secrets", async () => {
  const fakeSk = makeFakeSkKey("doctor99887766");
  const off = await runCli(["doctor", "--offline"], {
    OMNIMUX_ACCESS_TOKEN: "",
    OMNIMUX_USER_ID: "",
  });
  assert.equal(off.status, 0, off.stderr);
  const offEnv = JSON.parse(off.stdout);
  assert.equal(offEnv.ok, true);
  assert.equal(offEnv.meta.command, "doctor");
  assert.equal(offEnv.data.offline, true);
  assert.equal(offEnv.data.checks.find((c) => c.id === "gateway").status, "skipped");

  let selfFail = false;
  const gw = await startMockGateway((req, res) => {
    if (req.url === "/api/status") {
      jsonReply(res, 200, { success: true, data: { system_name: "OmniMux" } });
      return;
    }
    if (req.url === "/api/user/self") {
      if (selfFail) {
        jsonReply(res, 401, { success: false, message: "invalid access token" });
        return;
      }
      jsonReply(res, 200, { success: true, data: { id: 42, username: "demo", group: "default" } });
      return;
    }
    jsonReply(res, 404, { success: false });
  });

  try {
    const liveOk = await runCli(["doctor", "--base-url", gw.baseUrl]);
    assert.equal(liveOk.status, 0, liveOk.stderr);
    const liveEnv = JSON.parse(liveOk.stdout);
    assert.equal(liveEnv.data.healthy, true);
    const gwCheck = liveEnv.data.checks.find((c) => c.id === "gateway");
    assert.equal(gwCheck.status, "pass");
    assert.equal(gwCheck.details.auth_verified, true);
    assert.equal(gwCheck.details.username, "demo");

    selfFail = true;
    const authFail = await runCli(["doctor", "--base-url", gw.baseUrl]);
    assert.equal(authFail.status, 0, authFail.stderr);
    const failEnv = JSON.parse(authFail.stdout);
    assert.equal(failEnv.data.healthy, false);
    const failGwCheck = failEnv.data.checks.find((c) => c.id === "gateway");
    assert.equal(failGwCheck.status, "fail");
    assert.equal(failGwCheck.details.auth_verified, false);
    selfFail = false;

    const badSk = await runCli(["doctor", "--base-url", gw.baseUrl], {
      OMNIMUX_ACCESS_TOKEN: fakeSk,
    });
    assert.equal(badSk.status, 0, badSk.stderr);
    assert.equal(badSk.stdout.includes(fakeSk), false, "doctor must never leak sk- token");
    assert.equal(badSk.stderr.includes(fakeSk), false);
    const skEnv = JSON.parse(badSk.stdout);
    assert.equal(skEnv.data.healthy, false);
    const authCheck = skEnv.data.checks.find((c) => c.id === "auth");
    assert.equal(authCheck.status, "warn");
    assert.equal(authCheck.details.looks_like_sk_key, true);
  } finally {
    await gw.close();
  }
});

test("CLI bin forwards inspiration --category/--model/--group and allows unauthenticated help", async () => {
  const unauthHelp = await runCli(["inspiration", "help"], {
    OMNIMUX_ACCESS_TOKEN: "",
    OMNIMUX_USER_ID: "",
  });
  assert.equal(unauthHelp.status, 0, unauthHelp.stderr);
  const helpEnv = JSON.parse(unauthHelp.stdout);
  assert.equal(helpEnv.ok, true);
  assert.equal(helpEnv.meta.command, "inspiration");
  assert.ok(helpEnv.data.usage.includes("omnimux inspiration"));

  const unauthBare = await runCli(["inspiration"], {
    OMNIMUX_ACCESS_TOKEN: "",
    OMNIMUX_USER_ID: "",
  });
  assert.equal(unauthBare.status, 0, unauthBare.stderr);

  const gw = await startMockGateway((req, res) => {
    if (req.url.startsWith("/api/inspiration/v1/categories")) {
      jsonReply(res, 200, { success: true, data: { items: [{ key: "product-ads", name: "产品广告" }] } });
      return;
    }
    if (req.url === "/api/inspiration/v1/share") {
      jsonReply(res, 200, {
        success: true,
        data: { share_id: "insp_bin_1", share_url: "https://omnimux.ai/s/insp_bin_1" },
      });
      return;
    }
    jsonReply(res, 404, { success: false, url: req.url });
  });

  try {
    const cat = await runCli(["inspiration", "categories", "--group=ecommerce", "--base-url", gw.baseUrl]);
    assert.equal(cat.status, 0, cat.stderr);
    const catReq = gw.requests.find((r) => r.url.startsWith("/api/inspiration/v1/categories"));
    assert.equal(catReq.url, "/api/inspiration/v1/categories?group=ecommerce");

    const pub = await runCli([
      "inspiration",
      "publish",
      "--category",
      "product-ads",
      "-m",
      "wan-3.0",
      "--title",
      "Serum clip",
      "--prompt",
      "clean studio product shot",
      "--media",
      "https://example.com/clip.mp4",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(pub.status, 0, pub.stderr);
    const pubReq = gw.requests.find((r) => r.url === "/api/inspiration/v1/share");
    assert.ok(pubReq, "expected /api/inspiration/v1/publish POST");
    assert.equal(pubReq.body.category, "product-ads");
    assert.equal(pubReq.body.model, "wan-3.0");
  } finally {
    await gw.close();
  }
});
