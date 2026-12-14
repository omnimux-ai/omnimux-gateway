/**
 * End-to-end spawned-process tests for `omnimux research` and schema registration.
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

const RESEARCH_LEAVES = [
  "research.transcript",
  "research.search",
  "research.channel",
  "research.comments",
  "research.video",
];

function startMockGateway(handler) {
  return new Promise((resolve, reject) => {
    const requests = [];
    const server = http.createServer((req, res) => {
      const chunks = [];
      req.on("data", (c) => chunks.push(c));
      req.on("end", () => {
        const rawBody = Buffer.concat(chunks).toString("utf8");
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
        });
        handler({ method: req.method, url: req.url, headers: req.headers, body }, res);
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

function runCli(args, env = {}, timeoutMs = 12000) {
  const configDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-research-cli-"));
  return new Promise((resolve, reject) => {
    const child = spawn(RUNTIME, [BIN, ...args], {
      cwd: path.join(__dirname, ".."),
      env: {
        ...process.env,
        OMNIMUX_CONFIG_DIR: configDir,
        OMNIMUX_AUTO_UPDATE: "0",
        OMNIMUX_ACCESS_TOKEN: "dummy-pat-for-mock-tests",
        OMNIMUX_USER_ID: "42",
        OMNIMUX_BASE_URL: "",
        ...env,
      },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (chunk) => {
      stdout += chunk;
    });
    child.stderr.on("data", (chunk) => {
      stderr += chunk;
    });
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      fs.rmSync(configDir, { recursive: true, force: true });
      reject(new Error(`CLI timed out for args: ${args.join(" ")}`));
    }, timeoutMs);
    child.once("error", (err) => {
      clearTimeout(timer);
      fs.rmSync(configDir, { recursive: true, force: true });
      reject(err);
    });
    child.once("close", (status, signal) => {
      clearTimeout(timer);
      fs.rmSync(configDir, { recursive: true, force: true });
      resolve({ status, signal, stdout, stderr });
    });
  });
}

function jsonReply(res, status, body, extraHeaders = {}) {
  res.writeHead(status, {
    "Content-Type": "application/json",
    "X-Request-Id": "req_research_test_01",
    ...extraHeaders,
  });
  res.end(JSON.stringify(body));
}

test("schema registers all 5 research leaves with auth, risk, dry_run, parameters, and output", async () => {
  const catalogRun = await runCli(["schema"]);
  assert.equal(catalogRun.status, 0, catalogRun.stderr);
  assert.equal(catalogRun.stderr, "");
  const catalogEnv = JSON.parse(catalogRun.stdout);
  assert.equal(catalogEnv.ok, true);

  for (const name of RESEARCH_LEAVES) {
    const inCatalog = catalogEnv.data.commands.find((c) => c.name === name);
    assert.ok(inCatalog, `missing ${name} in schema catalog`);

    const leafRun = await runCli(["schema", name]);
    assert.equal(leafRun.status, 0, leafRun.stderr);
    const leafEnv = JSON.parse(leafRun.stdout);
    assert.equal(leafEnv.ok, true);
    const cmd = leafEnv.data.command;
    assert.equal(cmd.name, name);
    assert.equal(cmd.auth, "full");
    assert.equal(cmd.risk, "read");
    assert.equal(cmd.dry_run, true);
    assert.equal(cmd.dry_run_mode, "server");
    assert.ok(Array.isArray(cmd.flags), `${name} must declare flags`);
    assert.ok(cmd.output && Array.isArray(cmd.output.fields), `${name} must declare output fields`);
  }
});

test("research transcript parses flags and boolean --asr-fallback without swallowing URL", async () => {
  const gw = await startMockGateway((req, res) => {
    assert.equal(req.method, "POST");
    assert.equal(req.url, "/api/research/v1/transcript");
    assert.equal(req.headers.authorization, "Bearer dummy-pat-for-mock-tests");
    assert.equal(req.headers["new-api-user"], "42");
    jsonReply(res, 200, {
      success: true,
      data: {
        platform: "tiktok",
        video_id: "7717060767236902158",
        url: req.body.url,
        has_captions: true,
        reason: null,
        language: "eng-US",
        source_tier: "web_direct",
        opening_text: "Did Google just kill Canva?",
        segments: [{ start_ms: 0, end_ms: 2280, text: "Did Google just kill Canva?" }],
        full_text_chars: 1120,
        cost_usd: 0,
      },
    });
  });

  try {
    const targetUrl = "https://www.tiktok.com/@mason.automate/video/7717060767236902158";
    const r = await runCli([
      "research",
      "transcript",
      "--asr-fallback",
      targetUrl,
      "--head-sec=12",
      "--head-chars=180",
      "--lang=en",
      "--pretty",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(r.status, 0, r.stderr);
    assert.equal(r.stderr, "");
    assert.equal(gw.requests.length, 1);
    assert.deepEqual(gw.requests[0].body, {
      url: targetUrl,
      head_sec: 12,
      head_chars: 180,
      lang: "en",
      asr_fallback: true,
      dry_run: false,
    });

    const env = JSON.parse(r.stdout);
    assert.equal(env.ok, true);
    assert.equal(env.meta.command, "research.transcript");
    assert.equal(env.meta.contract_version, 1);
    assert.equal(env.meta.cost_usd, 0);
    assert.equal(env.data.source_tier, "web_direct");
    assert.equal(env.data.opening_text, "Did Google just kill Canva?");
  } finally {
    await gw.close();
  }
});

test("research search preserves bin.js-intercepted flags and null views", async () => {
  const gw = await startMockGateway((req, res) => {
    assert.equal(req.url, "/api/research/v1/search");
    jsonReply(res, 200, {
      success: true,
      data: {
        platform: "douyin",
        query: req.body.query,
        range: req.body.range,
        sort: req.body.sort,
        items: [
          {
            platform: "douyin",
            id: "7717150431624957210",
            url: "https://www.douyin.com/video/7717150431624957210",
            title: "Nano Banana Demo",
            author_handle: "creator1",
            author_name: "Creator One",
            published_at: "2026-12-09T04:05:00Z",
            duration_sec: 95,
            views: null,
            likes: 4662,
            comments: 125,
            shares: 2046,
            collects: 5200,
            thumbnail_url: "https://example.test/thumb.jpg",
            signals: ["high_save_tutorial"],
          },
        ],
        warnings: [],
        cost_usd: 0.002857,
      },
    });
  });

  try {
    const r = await runCli([
      "research",
      "search",
      "--platform=dy",
      "--query",
      "Nano Banana",
      "--range=7d",
      "--sort=likes",
      "--limit=10",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(r.status, 0, r.stderr);
    assert.equal(gw.requests.length, 1);
    assert.deepEqual(gw.requests[0].body, {
      platform: "dy",
      query: "Nano Banana",
      range: "7d",
      sort: "likes",
      limit: 10,
      dry_run: false,
    });

    const env = JSON.parse(r.stdout);
    assert.equal(env.ok, true);
    assert.equal(env.meta.command, "research.search");
    assert.equal(env.meta.cost_usd, 0.002857);
    assert.equal(env.data.items[0].views, null);
    assert.deepEqual(env.data.items[0].signals, ["high_save_tutorial"]);
  } finally {
    await gw.close();
  }
});

test("research channel sends include_retweets and preserves duration_split stats", async () => {
  const gw = await startMockGateway((req, res) => {
    assert.equal(req.url, "/api/research/v1/channel");
    jsonReply(res, 200, {
      success: true,
      data: {
        platform: "youtube",
        handle: "@TheoreticallyMedia",
        fallback_used: true,
        items: [
          {
            platform: "youtube",
            id: "vid1",
            url: "https://www.youtube.com/watch?v=vid1",
            title: "Outlier Video",
            author_handle: "@TheoreticallyMedia",
            author_name: "Theoretically Media",
            published_at: "2026-12-08T10:00:00Z",
            duration_sec: 120,
            views: 90000,
            likes: 3000,
            comments: 120,
            shares: null,
            collects: null,
            thumbnail_url: "https://example.test/yt.jpg",
            signals: ["channel_outlier"],
            outlier_ratio: 3.75,
          },
        ],
        stats: {
          primary_metric: "views",
          count: 10,
          max_metric: 90000,
          median_metric: 24000,
          duration_split: {
            short: { count: 4, median: 18000 },
            long: { count: 6, median: 28000 },
          },
        },
        warnings: [],
        cost_usd: 0.005714,
      },
    });
  });

  try {
    const r = await runCli([
      "research",
      "channel",
      "--platform=yt",
      "--handle=@TheoreticallyMedia",
      "--limit=10",
      "--include-retweets",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(r.status, 0, r.stderr);
    assert.deepEqual(gw.requests[0].body, {
      platform: "yt",
      handle: "@TheoreticallyMedia",
      limit: 10,
      include_retweets: true,
      dry_run: false,
    });
    const env = JSON.parse(r.stdout);
    assert.equal(env.meta.command, "research.channel");
    assert.equal(env.data.fallback_used, true);
    assert.equal(env.data.stats.duration_split.short.count, 4);
    assert.equal(env.data.items[0].outlier_ratio, 3.75);
  } finally {
    await gw.close();
  }
});

test("research comments posts target URL, limit, top and returns sorted comments", async () => {
  const gw = await startMockGateway((req, res) => {
    assert.equal(req.url, "/api/research/v1/comments");
    jsonReply(res, 200, {
      success: true,
      data: {
        platform: "tiktok",
        target_id: "7717060767236902158",
        url: req.body.url,
        comments: [
          {
            comment_id: "c1",
            author: "alice",
            text: "Clean workflow",
            likes: 412,
            reply_count: 9,
            published_at: "2026-12-09T01:00:00Z",
          },
        ],
        cost_usd: 0.002857,
      },
    });
  });

  try {
    const targetUrl = "https://www.tiktok.com/@mason.automate/video/7717060767236902158";
    const r = await runCli([
      "research",
      "comments",
      targetUrl,
      "--limit=20",
      "--top=6",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(r.status, 0, r.stderr);
    assert.deepEqual(gw.requests[0].body, {
      url: targetUrl,
      limit: 20,
      top: 6,
      dry_run: false,
    });
    const env = JSON.parse(r.stdout);
    assert.equal(env.meta.command, "research.comments");
    assert.equal(env.data.comments[0].likes, 412);
    assert.equal(env.meta.cost_usd, 0.002857);
  } finally {
    await gw.close();
  }
});

test("--dry-run forwards dry_run=true for all 5 leaves and yields zero cost_usd", async () => {
  const gw = await startMockGateway((req, res) => {
    jsonReply(res, 200, {
      success: true,
      data: {
        dry_run: true,
        estimated_max_cost_usd: 0.002857,
        requires_payment: true,
        cost_usd: 0,
      },
    });
  });

  try {
    const cases = [
      ["research", "transcript", "https://www.tiktok.com/@a/video/123", "--dry-run"],
      ["research", "search", "--platform=dy", "--query=ai", "--dry-run"],
      ["research", "channel", "--platform=yt", "--handle=@a", "--dry-run"],
      ["research", "comments", "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "--dry-run"],
      ["research", "video", "https://weixin.qq.com/sph/APtsHSVBEW", "--dry-run"],
    ];
    for (const args of cases) {
      const r = await runCli([...args, "--base-url", gw.baseUrl]);
      assert.equal(r.status, 0, r.stderr);
      const env = JSON.parse(r.stdout);
      assert.equal(env.ok, true);
      assert.equal(env.data.dry_run, true);
      assert.equal(env.data.estimated_max_cost_usd, 0.002857);
      assert.equal(env.meta.cost_usd, 0);
    }
    assert.equal(gw.requests.length, 5);
    for (const req of gw.requests) {
      assert.equal(req.body.dry_run, true);
    }
  } finally {
    await gw.close();
  }
});

test("client-side usage validation rejects invalid args with exit 3 and zero HTTP calls", async () => {
  const gw = await startMockGateway((_req, res) => {
    jsonReply(res, 500, { code: "unexpected_network" });
  });

  try {
    const badInvocations = [
      ["research", "transcript"],
      ["research", "search", "--platform=invalid", "--query=ai"],
      ["research", "search", "--platform=yt"],
      ["research", "search", "--platform=yt", "--query=ai", "--range=90d"],
      ["research", "search", "--platform=yt", "--query=ai", "--sort=unknown"],
      ["research", "search", "--platform=yt", "--query=ai", "--limit=0"],
      ["research", "channel", "--platform=rd", "--handle=@x"],
      ["research", "comments"],
      ["research", "video"],
      ["research", "video", "https://weixin.qq.com/sph/APtsHSVBEW", "--quality=bad!spec"],
      ["research", "unknown-sub"],
    ];
    for (const args of badInvocations) {
      const r = await runCli([...args, "--base-url", gw.baseUrl]);
      assert.equal(r.status, 3, `expected exit 3 for ${args.join(" ")}, got ${r.status}`);
      assert.equal(r.stdout, "");
      const env = JSON.parse(r.stderr);
      assert.equal(env.ok, false);
      assert.equal(env.error.type, "usage");
    }
    assert.equal(gw.requests.length, 0);
  } finally {
    await gw.close();
  }
});

test("research normalized error subtypes map cleanly to CLI error envelopes", async () => {
  const cases = [
    {
      name: "unsupported_platform",
      status: 400,
      payload: { code: "unsupported_platform", message: "unsupported platform: vimeo" },
      expectedRetryable: false,
    },
    {
      name: "rate_limited",
      status: 429,
      payload: { code: "rate_limited", message: "rate limited by upstream", retry_after_sec: 17 },
      expectedRetryable: true,
      expectedRetryAfter: 17,
    },
    {
      name: "upstream_blocked",
      status: 502,
      payload: { code: "upstream_blocked", message: "anti-bot verification required" },
      expectedRetryable: false,
    },
    {
      name: "upstream_unavailable",
      status: 503,
      payload: { code: "upstream_unavailable", message: "transient upstream timeout" },
      expectedRetryable: true,
    },
    {
      name: "insufficient_balance",
      status: 402,
      payload: { code: "insufficient_balance", message: "insufficient quota balance" },
      expectedRetryable: false,
    },
  ];

  for (const tc of cases) {
    const gw = await startMockGateway((_req, res) => {
      jsonReply(res, tc.status, tc.payload);
    });
    try {
      const r = await runCli([
        "research",
        "comments",
        "https://www.tiktok.com/@a/video/123",
        "--base-url",
        gw.baseUrl,
      ]);
      assert.equal(r.status, 1, `expected exit 1 for ${tc.name}, got ${r.status}`);
      assert.equal(r.stdout, "");
      const env = JSON.parse(r.stderr);
      assert.equal(env.ok, false);
      assert.equal(env.error.type, "api");
      assert.equal(env.error.subtype, tc.name);
      assert.equal(env.error.retryable, tc.expectedRetryable);
      assert.equal(env.meta.command, "research.comments");
      if (tc.expectedRetryAfter) {
        assert.equal(env.error.retry_after_sec, tc.expectedRetryAfter);
      }
    } finally {
      await gw.close();
    }
  }
});

test("stdout and stderr redact sk- keys, bearer tokens, cookies, and signed CDN URLs", async () => {
  const secretKey = ["sk", "aaaa", "00001111"].join("-");
  const bearerVal = "secret_token_xyz_9988";
  const cookieVal = "sessionid=abc_secret_cookie";
  const signedSig = "deadbeefcafe123456";
  const signedUrl = `https://v16-webapp-prime.tiktok.com/caption.vtt?x-expires=999999&x-signature=${signedSig}`;

  const gw = await startMockGateway((req, res) => {
    if (req.body.url.includes("error-case")) {
      jsonReply(res, 502, {
        code: "upstream_blocked",
        message: `failed key=${secretKey} Bearer ${bearerVal}\nCookie: ${cookieVal}\nurl=${signedUrl}`,
      });
      return;
    }
    jsonReply(res, 200, {
      success: true,
      data: {
        platform: "tiktok",
        video_id: "123",
        url: req.body.url,
        has_captions: true,
        reason: null,
        language: "en",
        source_tier: "web_direct",
        opening_text: `leaked ${secretKey} Bearer ${bearerVal} ${signedUrl}`,
        segments: [],
        full_text_chars: 10,
        cost_usd: 0,
      },
    });
  });

  try {
    const okRun = await runCli([
      "research",
      "transcript",
      "https://www.tiktok.com/@a/video/123",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(okRun.status, 0, okRun.stderr);
    for (const secret of [secretKey, bearerVal, signedSig]) {
      assert.equal(okRun.stdout.includes(secret), false, `stdout leaked ${secret}`);
      assert.equal(okRun.stderr.includes(secret), false, `stderr leaked ${secret}`);
    }
    assert.ok(okRun.stdout.includes("[PRIVATE_MEDIA_URL]"));

    const errRun = await runCli([
      "research",
      "transcript",
      "https://www.tiktok.com/@a/video/error-case",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(errRun.status, 1);
    for (const secret of [secretKey, bearerVal, cookieVal, signedSig]) {
      assert.equal(errRun.stdout.includes(secret), false, `stdout leaked ${secret}`);
      assert.equal(errRun.stderr.includes(secret), false, `stderr leaked ${secret}`);
    }
  } finally {
    await gw.close();
  }
});

test("all 5 research leaves pass timeoutMs=90000 and noRetry=true to ctx.api", async () => {
  const { run } = require("../src/commands/research");
  const recorded = [];
  const baseCtx = {
    flags: {},
    dryRun: false,
    out: { ok: () => {} },
    api: async (method, urlPath, body, extraHeaders, requestOptions) => {
      recorded.push({ method, urlPath, body, extraHeaders, requestOptions });
      return { success: true, data: { cost_usd: 0 } };
    },
  };

  await run({ ...baseCtx, args: ["transcript", "https://www.tiktok.com/@a/video/12345678"] });
  await run({ ...baseCtx, args: ["search", "--platform=yt", "--query=ai"] });
  await run({ ...baseCtx, args: ["channel", "--platform=yt", "--handle=@test"] });
  await run({ ...baseCtx, args: ["comments", "https://www.youtube.com/watch?v=dQw4w9WgXcQ"] });
  await run({ ...baseCtx, args: ["video", "https://weixin.qq.com/sph/APtsHSVBEW"] });

  assert.equal(recorded.length, 5);
  for (const call of recorded) {
    assert.equal(call.method, "POST");
    assert.deepEqual(call.requestOptions, { timeoutMs: 90000, noRetry: true });
  }
});

test("research video extracts variants and downloads validated MP4 with --output", async () => {
  const mp4Bytes = Buffer.concat([
    Buffer.from([0x00, 0x00, 0x00, 0x20, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0x00, 0x00, 0x02, 0x00]),
    Buffer.from("mock-mp4-video-payload"),
  ]);
  let mediaRequests = 0;
  let videoApiRequests = 0;
  const gw = await startMockGateway((req, res) => {
    if (req.method === "POST" && req.url === "/api/research/v1/video") {
      videoApiRequests++;
      assert.deepEqual(req.body, {
        url: "https://weixin.qq.com/sph/APtsHSVBEW",
        quality: "xWR111",
        dry_run: false,
      });
      jsonReply(res, 200, {
        success: true,
        data: {
          platform: "wechat_channels",
          id: "15071958256936099184",
          url: req.body.url,
          selected_quality: "xWR111",
          stream_url: "/api/research/v1/media?t=video&u=abc&e=9999999999&s=sig",
          download_url: "/api/research/v1/media?t=video&u=abc&e=9999999999&s=sig&dl=1",
          variants: [],
          warnings: [],
          cost_usd: 0.01,
        },
      });
      return;
    }
    if (req.method === "GET" && req.url.startsWith("/api/research/v1/media?")) {
      mediaRequests++;
      assert.equal(req.headers.authorization, undefined);
      res.writeHead(200, {
        "Content-Type": "video/mp4",
        "Content-Length": String(mp4Bytes.length),
      });
      res.end(mp4Bytes);
      return;
    }
    jsonReply(res, 404, { error: "not found" });
  });

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-wx-video-"));
  const outFile = path.join(tmpDir, "out.mp4");
  try {
    const r = await runCli([
      "research",
      "video",
      "https://weixin.qq.com/sph/APtsHSVBEW",
      "--quality=xWR111",
      "--output",
      outFile,
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(r.status, 0, r.stderr);
    const env = JSON.parse(r.stdout);
    assert.equal(env.ok, true);
    assert.equal(env.meta.command, "research.video");
    assert.equal(env.meta.cost_usd, 0.01);
    assert.equal(env.data.saved_path, outFile);
    assert.equal(env.data.saved_bytes, mp4Bytes.length);
    assert.deepEqual(fs.readFileSync(outFile), mp4Bytes);
    assert.equal(mediaRequests, 1);

    // Existing file without --overwrite must fail BEFORE hitting POST /api/research/v1/video.
    const callsBefore = videoApiRequests;
    const dupRun = await runCli([
      "research",
      "video",
      "https://weixin.qq.com/sph/APtsHSVBEW",
      "--quality=xWR111",
      "--output",
      outFile,
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(dupRun.status, 3);
    assert.equal(videoApiRequests, callsBefore);

    // Existing directory with --overwrite must fail BEFORE hitting POST /api/research/v1/video.
    const dirErrRun = await runCli([
      "research",
      "video",
      "https://weixin.qq.com/sph/APtsHSVBEW",
      "--quality=xWR111",
      "--output",
      tmpDir,
      "--overwrite",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(dirErrRun.status, 3);
    assert.equal(videoApiRequests, callsBefore);

    // Passing --overwrite succeeds and replaces the file.
    const owRun = await runCli([
      "research",
      "video",
      "https://weixin.qq.com/sph/APtsHSVBEW",
      "--quality=xWR111",
      "--output",
      outFile,
      "--overwrite",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(owRun.status, 0, owRun.stderr);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
    await gw.close();
  }
});

test("research video schema and multi-platform --dry-run / download work for non-WeChat URLs", async () => {
  const schemaRun = await runCli(["schema", "research.video"]);
  assert.equal(schemaRun.status, 0, schemaRun.stderr);
  const schemaEnv = JSON.parse(schemaRun.stdout);
  assert.equal(schemaEnv.ok, true);
  assert.match(schemaEnv.data.command.description, /Douyin/);
  assert.match(schemaEnv.data.command.description, /Bilibili/);

  const mp4Bytes = Buffer.concat([
    Buffer.from([0x00, 0x00, 0x00, 0x20, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0x00, 0x00, 0x02, 0x00]),
    Buffer.from("mock-douyin-mp4"),
  ]);
  const gw = await startMockGateway((req, res) => {
    if (req.method === "POST" && req.url === "/api/research/v1/video") {
      if (req.body.dry_run) {
        jsonReply(res, 200, {
          success: true,
          data: {
            dry_run: true,
            action: "research.video",
            platform: "bilibili",
            planned_channel: "managed_data_api",
            requires_payment: true,
            estimated_max_cost_usd: 0.005714,
            cost_usd: 0,
          },
        });
        return;
      }
      jsonReply(res, 200, {
        success: true,
        data: {
          platform: "douyin",
          id: "7717150431624957210",
          url: req.body.url,
          selected_quality: "1080p",
          stream_url: "/api/research/v1/media?p=douyin&t=video&u=abc&e=9999999999&s=sig",
          download_url: "/api/research/v1/media?p=douyin&t=video&u=abc&e=9999999999&s=sig&dl=1",
          variants: [],
          warnings: [],
          cost_usd: 0.002857,
        },
      });
      return;
    }
    if (req.method === "GET" && req.url.startsWith("/api/research/v1/media?")) {
      res.writeHead(200, {
        "Content-Type": "video/mp4",
        "Content-Length": String(mp4Bytes.length),
      });
      res.end(mp4Bytes);
      return;
    }
    jsonReply(res, 404, { error: "not found" });
  });

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-multi-video-"));
  const outFile = path.join(tmpDir, "douyin.mp4");
  try {
    const dryRun = await runCli([
      "research",
      "video",
      "https://www.bilibili.com/video/BV1xx411c7XD",
      "--dry-run",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(dryRun.status, 0, dryRun.stderr);
    const dryEnv = JSON.parse(dryRun.stdout);
    assert.equal(dryEnv.data.platform, "bilibili");
    assert.equal(dryEnv.meta.cost_usd, 0);

    const dlRun = await runCli([
      "research",
      "video",
      "https://www.douyin.com/video/7717150431624957210",
      "--output",
      outFile,
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(dlRun.status, 0, dlRun.stderr);
    const dlEnv = JSON.parse(dlRun.stdout);
    assert.equal(dlEnv.data.platform, "douyin");
    assert.equal(dlEnv.data.saved_path, outFile);
    assert.deepEqual(fs.readFileSync(outFile), mp4Bytes);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
    await gw.close();
  }
});
