const { test } = require("node:test");
const assert = require("node:assert/strict");

const { parseInspirationFlags, run } = require("../src/commands/inspiration");

test("parseInspirationFlags: parses category, title, prompt, media", () => {
  const { flags, positional } = parseInspirationFlags([
    "publish",
    "--category",
    "电影街景",
    "--title",
    "90年代曼哈顿",
    "--prompt",
    '{"format":"16:9"}',
    "--model",
    "Seedance 2.5",
    "--media",
    "https://example.com/video.mp4",
    "--cover",
    "https://example.com/cover.jpg",
  ]);

  assert.deepEqual(positional, ["publish"]);
  assert.equal(flags.category, "电影街景");
  assert.equal(flags.title, "90年代曼哈顿");
  assert.equal(flags.prompt, '{"format":"16:9"}');
  assert.equal(flags.model, "Seedance 2.5");
  assert.equal(flags.mediaUrl, "https://example.com/video.mp4");
  assert.equal(flags.coverUrl, "https://example.com/cover.jpg");
});

test("inspiration publish: throws UsageError when category is missing", async () => {
  await assert.rejects(
    async () => {
      await run(
        ["publish", "--title", "Title", "--prompt", "Prompt"],
        { baseUrl: "http://127.0.0.1", accessToken: "test" },
        {}
      );
    },
    {
      name: "UsageError",
      message: /必须包含灵感分类才能发布/,
    }
  );
});

test("inspiration publish: throws UsageError when title or prompt is missing", async () => {
  await assert.rejects(
    async () => {
      await run(
        ["publish", "--category", "街景", "--prompt", "Prompt"],
        { baseUrl: "http://127.0.0.1", accessToken: "test" },
        {}
      );
    },
    {
      name: "UsageError",
      message: /必须包含灵感核心数据/,
    }
  );

  await assert.rejects(
    async () => {
      await run(
        ["publish", "--category", "街景", "--title", "Title"],
        { baseUrl: "http://127.0.0.1", accessToken: "test" },
        {}
      );
    },
    {
      name: "UsageError",
      message: /必须包含灵感核心数据/,
    }
  );
});

test("inspiration get: throws UsageError when share_id is missing", async () => {
  await assert.rejects(
    async () => {
      await run(
        ["get"],
        { baseUrl: "http://127.0.0.1", accessToken: "test" },
        {}
      );
    },
    {
      name: "UsageError",
      message: /usage: omnimux inspiration get <share_id>/,
    }
  );
});

test("parseInspirationFlags: parses share id and expire", () => {
  const { flags, positional } = parseInspirationFlags([
    "share",
    "2789",
    "--expire",
    "3days",
  ]);

  assert.deepEqual(positional, ["share", "2789"]);
  assert.equal(flags.expire, "3days");
});

test("parseInspirationFlags: accepts --id and --inspiration-id as the id spelling", () => {
  assert.equal(parseInspirationFlags(["share", "--id", "2789"]).flags.id, "2789");
  assert.equal(
    parseInspirationFlags(["share", "--inspiration-id=2789"]).flags.id,
    "2789"
  );
});

test("inspiration share: throws UsageError when the inspiration id is missing", async () => {
  await assert.rejects(
    async () => {
      await run(
        ["share"],
        { baseUrl: "http://127.0.0.1", accessToken: "test" },
        {}
      );
    },
    {
      name: "UsageError",
      message: /usage: omnimux inspiration share <inspiration_id>/,
    }
  );
});

test("uploadGatewayFile: throws UsageError when file does not exist", async () => {
  const { uploadGatewayFile } = require("../src/lib/upload");
  await assert.rejects(
    async () => {
      await uploadGatewayFile(
        { baseUrl: "http://127.0.0.1", accessToken: "test" },
        "/path/to/nonexistent/media-file.mp4"
      );
    },
    {
      name: "UsageError",
      message: /file not found/,
    }
  );
});

test("inspiration publish: uploads local file automatically when path exists", async () => {
  const os = require("os");
  const fs = require("fs");
  const path = require("path");

  // Create temporary local file
  const tmpFile = path.join(os.tmpdir(), `test-local-media-${Date.now()}.png`);
  fs.writeFileSync(tmpFile, Buffer.from("fake-image-bytes"));

  let uploadedFile = false;
  let publishPayload = null;

  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts) => {
    const urlStr = String(url);
    if (urlStr.includes("/api/v1/files/upload/stream")) {
      uploadedFile = true;
      return {
        ok: true,
        status: 200,
        headers: new Headers({ "content-type": "application/json" }),
        text: async () =>
          JSON.stringify({
            success: true,
            code: 200,
            data: {
              file_id: "file_mock_123456",
              file_url: "https://omnimux.ai/api/v1/files/download/file_mock_123456",
            },
          }),
      };
    }
    if (urlStr.includes("/api/inspiration/v1/share")) {
      publishPayload = JSON.parse(opts.body);
      return {
        ok: true,
        status: 200,
        headers: new Headers({ "content-type": "application/json" }),
        text: async () =>
          JSON.stringify({
            success: true,
            data: {
              share_id: "insp_mock_789",
              share_url: "https://omnimux.ai/s/insp_mock_789",
            },
          }),
      };
    }
    return originalFetch(url, opts);
  };

  try {
    await run(
      [
        "publish",
        "--category",
        "带货短剧",
        "--title",
        "本地图片测试",
        "--prompt",
        "提示词内容",
        "--media",
        tmpFile,
      ],
      { baseUrl: "http://127.0.0.1", accessToken: "test-token" },
      {}
    );

    assert.equal(uploadedFile, true, "Local media file must be uploaded to gateway file service first");
    assert.ok(publishPayload, "Share payload must be submitted");
    assert.equal(
      publishPayload.media_url,
      "https://omnimux.ai/api/v1/files/download/file_mock_123456",
      "Media URL must be replaced with the R2 download URL"
    );
    assert.equal(publishPayload.media_type, "image", "Media type should default to image for .png");
  } finally {
    globalThis.fetch = originalFetch;
    try {
      fs.unlinkSync(tmpFile);
    } catch {}
  }
});

test("parseInspirationFlags: parses group flag for categories", () => {
  assert.equal(parseInspirationFlags(["categories", "--group", "ecommerce"]).flags.group, "ecommerce");
  assert.equal(parseInspirationFlags(["categories", "--group=video"]).flags.group, "video");
});

test("inspiration categories: fetches category dictionary", async () => {
  let requestedUrl = "";
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts) => {
    requestedUrl = String(url);
    return {
      ok: true,
      status: 200,
      headers: new Headers({ "content-type": "application/json" }),
      text: async () =>
        JSON.stringify({
          success: true,
          data: {
            total: 2,
            items: [
              { key: "ecommerce-main-image", name: "电商主图" },
              { key: "product-ads", name: "产品广告" },
            ],
          },
        }),
    };
  };

  try {
    await run(["categories", "--group", "ecommerce"], { baseUrl: "http://127.0.0.1" }, {});
    assert.ok(requestedUrl.includes("/api/inspiration/v1/categories?group=ecommerce"));
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("inspiration public browses without auth, resolves relative media URLs, and rejects bad country", async () => {
  const http = require("node:http");
  const { spawn } = require("node:child_process");
  const os = require("node:os");
  const fs = require("node:fs");
  const path = require("node:path");

  let lastQuery = "";
  const server = http.createServer((req, res) => {
    if (req.url && req.url.startsWith("/api/inspiration/v1/public/inspirations")) {
      lastQuery = req.url;
      res.writeHead(200, { "content-type": "application/json" });
      res.end(
        JSON.stringify({
          success: true,
          data: {
            total: 1,
            page: 1,
            page_size: 5,
            items: [
              {
                id: 77,
                coverUrl: "/api/inspiration/v1/public/media/cov.jpg",
                mediaUrls: ["/api/inspiration/v1/public/media/vid.mp4"],
              },
            ],
          },
        })
      );
      return;
    }
    res.writeHead(404);
    res.end();
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address();
  const baseUrl = `http://127.0.0.1:${port}`;
  const cfgDir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-insp-pub-"));
  try {
    const r = await new Promise((resolve, reject) => {
      const child = spawn(
        process.execPath,
        [path.join(__dirname, "..", "src", "bin.js"), "--base-url", baseUrl, "--no-auto-update", "inspiration", "public", "--country", "us", "--type", "video", "--page-size=5"],
        {
          stdio: ["ignore", "pipe", "pipe"],
          env: { ...process.env, OMNIMUX_CONFIG_DIR: cfgDir, OMNIMUX_AUTO_UPDATE: "0", OMNIMUX_ACCESS_TOKEN: "", OMNIMUX_USER_ID: "" },
        }
      );
      let stdout = "", stderr = "";
      child.stdout.on("data", (c) => { stdout += c; });
      child.stderr.on("data", (c) => { stderr += c; });
      child.once("error", reject);
      child.once("close", (status) => resolve({ status, stdout, stderr }));
    });
    assert.equal(r.status, 0, r.stderr);
    assert.ok(lastQuery.includes("country=US"));
    assert.ok(lastQuery.includes("type=video"));
    assert.ok(lastQuery.includes("page_size=5"));
    const env = JSON.parse(r.stdout);
    assert.equal(env.data.items[0].coverUrl, `${baseUrl}/api/inspiration/v1/public/media/cov.jpg`);
    assert.equal(env.data.items[0].mediaUrls[0], `${baseUrl}/api/inspiration/v1/public/media/vid.mp4`);

    await assert.rejects(
      run(["public", "--country", "USA"], { baseUrl: "http://127.0.0.1" }, {}),
      /2-letter country code/
    );
  } finally {
    fs.rmSync(cfgDir, { recursive: true, force: true });
    await new Promise((resolve) => server.close(resolve));
  }
});

test("inspiration list, item, tags, status, and dry-run publish/share work cleanly", async () => {
  const calls = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts) => {
    calls.push({ url: String(url), method: opts.method || "GET", body: opts.body ? JSON.parse(opts.body) : null });
    return {
      ok: true,
      status: 200,
      headers: new Headers({ "content-type": "application/json" }),
      text: async () => JSON.stringify({ success: true, data: { items: [], tags: ["ads"], enabled: true } }),
    };
  };

  try {
    await run(["status"], { baseUrl: "https://insp.example" }, {});
    await run(["list", "--query=serum", "--category", "product-ads", "--tags", "beauty,ugc", "--page-size=10"], { baseUrl: "https://insp.example", accessToken: "t", userId: "1" }, {});
    await run(["item", "99"], { baseUrl: "https://insp.example", accessToken: "t", userId: "1" }, {});
    await run(["tags"], { baseUrl: "https://insp.example", accessToken: "t", userId: "1" }, {});
    await run(["publish", "--category", "product-ads", "--title", "T", "--prompt", "P", "--dry-run"], { baseUrl: "https://insp.example", accessToken: "t", userId: "1" }, {});
    await run(["share", "99", "--expire=forever", "--dry-run"], { baseUrl: "https://insp.example", accessToken: "t", userId: "1" }, {});

    assert.equal(calls.length, 4);
    assert.ok(calls[0].url.endsWith("/api/inspiration/v1/status"));
    assert.equal(calls[1].method, "POST");
    assert.ok(calls[1].url.endsWith("/api/inspiration/v1/query"));
    assert.deepEqual(calls[1].body, { q: "serum", category: "product-ads", tags: ["beauty", "ugc"], page_size: 10 });
    assert.ok(calls[2].url.endsWith("/api/inspiration/v1/inspirations/99"));
    assert.ok(calls[3].url.endsWith("/api/inspiration/v1/tags"));
  } finally {
    globalThis.fetch = originalFetch;
  }
});
