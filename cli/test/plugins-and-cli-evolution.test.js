const { test } = require("node:test");
const assert = require("node:assert/strict");
const { spawn, spawnSync } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");

const CLI_ROOT = path.resolve(__dirname, "..");
const BIN = path.join(CLI_ROOT, "src", "bin.js");
const RUNTIME = process.execPath;
const BUILD_PLUGINS = path.join(CLI_ROOT, "scripts", "build-plugins.mjs");
const BUILD_EMBEDDED = path.join(CLI_ROOT, "scripts", "build-embedded-skills.mjs");
const UPLOAD_PY = path.join(CLI_ROOT, "plugin", "omnimux-mcp", "scripts", "upload_omnimux_file.py");
const DOWNLOAD_PY = path.join(CLI_ROOT, "plugin", "omnimux-mcp", "scripts", "download_omnimux_results.py");

function makeSandbox() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-evolution-test-"));
  const home = path.join(root, "home");
  const configDir = path.join(root, "config");
  const workbuddyDir = path.join(root, "workbuddy");
  const cwd = path.join(root, "project");
  fs.mkdirSync(home, { recursive: true });
  fs.mkdirSync(configDir, { recursive: true });
  fs.mkdirSync(workbuddyDir, { recursive: true });
  fs.mkdirSync(cwd, { recursive: true });
  return { root, home, configDir, workbuddyDir, cwd };
}

function runCli(sb, args, envOverrides = {}) {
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
      OMNIMUX_NO_SKILLS_NOTIFIER: "1",
      OMNIMUX_ACCESS_TOKEN: "",
      OMNIMUX_USER_ID: "",
      ...envOverrides,
    },
  });
}

function runCliAsync(sb, args, envOverrides = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(RUNTIME, [BIN, "--no-auto-update", ...args], {
      cwd: sb.cwd,
      stdio: ["ignore", "pipe", "pipe"],
      env: {
        ...process.env,
        HOME: sb.home,
        USERPROFILE: sb.home,
        OMNIMUX_HOME: sb.home,
        OMNIMUX_CONFIG_DIR: sb.configDir,
        WORKBUDDY_CONFIG_DIR: sb.workbuddyDir,
        OMNIMUX_AUTO_UPDATE: "0",
        OMNIMUX_NO_UPDATE_NOTIFIER: "1",
        OMNIMUX_NO_SKILLS_NOTIFIER: "1",
        OMNIMUX_ACCESS_TOKEN: "",
        OMNIMUX_USER_ID: "",
        ...envOverrides,
      },
    });
    let stdout = "";
    let stderr = "";
    child.stdout.setEncoding("utf8");
    child.stderr.setEncoding("utf8");
    child.stdout.on("data", (d) => {
      stdout += d;
    });
    child.stderr.on("data", (d) => {
      stderr += d;
    });
    child.on("error", reject);
    child.on("close", (code) => {
      resolve({ status: code, stdout, stderr });
    });
  });
}

function runPy(scriptPath, args, envOverrides = {}) {
  return spawnSync("python3", [scriptPath, ...args], {
    encoding: "utf8",
    env: {
      ...process.env,
      ...envOverrides,
    },
  });
}

function runPyAsync(scriptPath, args, envOverrides = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn("python3", [scriptPath, ...args], {
      stdio: ["ignore", "pipe", "pipe"],
      env: {
        ...process.env,
        ...envOverrides,
      },
    });
    let stdout = "";
    let stderr = "";
    child.stdout.setEncoding("utf8");
    child.stderr.setEncoding("utf8");
    child.stdout.on("data", (d) => {
      stdout += d;
    });
    child.stderr.on("data", (d) => {
      stderr += d;
    });
    child.on("error", reject);
    child.on("close", (code) => {
      resolve({ status: code, stdout, stderr });
    });
  });
}

function startHttpServer(handler) {
  return new Promise((resolve) => {
    const srv = http.createServer(handler);
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      resolve({
        baseUrl: `http://127.0.0.1:${addr.port}`,
        close: () => new Promise((r) => srv.close(r)),
      });
    });
  });
}

test("build-plugins produces deterministic <200KB core zip, valid manifests, and swaps OMNIMUX-MCP.md when skills included", () => {
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-plugin-build-"));
  try {
    const out1 = path.join(tmpRoot, "core1");
    const out2 = path.join(tmpRoot, "core2");
    const r1 = spawnSync(
      "node",
      [BUILD_PLUGINS, "--out-dir", out1, "--base-url", "https://gw.example.com", "--include-skills", "none"],
      { encoding: "utf8" }
    );
    assert.equal(r1.status, 0, r1.stderr);
    const meta1 = JSON.parse(r1.stdout);
    assert.ok(meta1.zipBytes > 0 && meta1.zipBytes < 204800, `expected <200KB zip, got ${meta1.zipBytes}`);

    const r2 = spawnSync(
      "node",
      [BUILD_PLUGINS, "--out-dir", out2, "--base-url", "https://gw.example.com", "--include-skills", "none"],
      { encoding: "utf8" }
    );
    assert.equal(r2.status, 0, r2.stderr);
    const meta2 = JSON.parse(r2.stdout);
    assert.equal(meta1.zipSha256, meta2.zipSha256, "ZIP output must be deterministic across runs");

    // Verify ZIP integrity & contents with Python stdlib zipfile (cross-platform Linux/macOS)
    const inspectPy = `
import hashlib, json, sys, zipfile
zip_path, sums_path = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(zip_path, "r") as zf:
    bad = zf.testzip()
    assert bad is None, f"corrupt zip member: {bad}"
    names = sorted(zf.namelist())
raw_zip_sha = hashlib.sha256(open(zip_path, "rb").read()).hexdigest()
sums = {}
for line in open(sums_path, "r", encoding="utf-8"):
    line = line.strip()
    if not line: continue
    h, name = line.split("  ", 1)
    sums[name] = h
assert sums.get("omnimux-plugins.zip") == raw_zip_sha
print(json.dumps({"names": names, "sumCount": len(sums)}))
`;
    const pyCheck = spawnSync("python3", ["-c", inspectPy, meta1.zipPath, meta1.sumsPath], { encoding: "utf8" });
    assert.equal(pyCheck.status, 0, pyCheck.stderr);
    const zipInfo = JSON.parse(pyCheck.stdout);

    for (const rel of [
      "omnimux/.claude-plugin/plugin.json",
      "omnimux/.codex-plugin/plugin.json",
      "omnimux/.cursor-plugin/plugin.json",
      "omnimux/.mcp.json",
      "omnimux/assets/icon.svg",
      "omnimux/mcp.json",
      "omnimux/plugin.json",
      "omnimux/skills/omnimux-mcp/SKILL.md",
      "omnimux/skills/omnimux-mcp/scripts/download_omnimux_results.py",
      "omnimux/skills/omnimux-mcp/scripts/upload_omnimux_file.py",
    ]) {
      assert.ok(zipInfo.names.includes(rel), `missing expected zip entry ${rel}`);
    }

    const mcpAgentJson = JSON.parse(fs.readFileSync(path.join(meta1.stageRoot, "mcp.json"), "utf8"));
    assert.equal(mcpAgentJson.mcpServers.omnimux.url, "https://gw.example.com/api/mcp");
    assert.equal(mcpAgentJson.mcpServers.omnimux.type, "streamable-http");

    const stdMcpJson = JSON.parse(fs.readFileSync(path.join(meta1.stageRoot, ".mcp.json"), "utf8"));
    assert.equal(stdMcpJson.mcpServers.omnimux.url, "https://gw.example.com/api/mcp");
    assert.equal(stdMcpJson.mcpServers.omnimux.type, "http");

    // --include-skills core: strips OMNIMUX.md, injects OMNIMUX-MCP.md, excludes CLI hub omnimux
    const outCore = path.join(tmpRoot, "with-core");
    const rCore = spawnSync(
      "node",
      [BUILD_PLUGINS, "--out-dir", outCore, "--base-url", "https://gw.example.com", "--include-skills", "core"],
      { encoding: "utf8" }
    );
    assert.equal(rCore.status, 0, rCore.stderr);
    const coreMeta = JSON.parse(rCore.stdout);
    const coreSkillsDir = path.join(coreMeta.stageRoot, "skills");
    assert.equal(fs.existsSync(path.join(coreSkillsDir, "omnimux")), false, "CLI hub skill must not be bundled");
    for (const coreSkillId of ["omnimux-research", "omnimux-influencer", "video-creation"]) {
      assert.ok(fs.existsSync(path.join(coreSkillsDir, coreSkillId, "SKILL.md")));
      assert.equal(fs.existsSync(path.join(coreSkillsDir, coreSkillId, "OMNIMUX.md")), false);
      assert.ok(fs.existsSync(path.join(coreSkillsDir, coreSkillId, "OMNIMUX-MCP.md")));
    }
  } finally {
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("upload_omnimux_file.py enforces HTTPS, SSRF, expiry, no-redirect, header stripping, and local mock upload", async () => {
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-py-up-"));
  const sampleFile = path.join(tmpRoot, "clip.txt");
  const sampleBytes = Buffer.from("hello omnimux video payload");
  fs.writeFileSync(sampleFile, sampleBytes);
  const expectedSha = crypto.createHash("sha256").update(sampleBytes).digest("hex");

  let receivedPut = null;
  let redirectFollowed = false;
  const srv = await startHttpServer((req, res) => {
    if (req.url === "/redirect") {
      res.writeHead(302, { Location: "/upload" });
      res.end();
      return;
    }
    if (req.url === "/redirected-dest") {
      redirectFollowed = true;
      res.writeHead(200);
      res.end();
      return;
    }
    if (req.url === "/upload" && req.method === "PUT") {
      const chunks = [];
      req.on("data", (c) => chunks.push(c));
      req.on("end", () => {
        receivedPut = {
          headers: req.headers,
          body: Buffer.concat(chunks).toString("utf8"),
        };
        res.writeHead(200, { ETag: '"etag-mock-1"' });
        res.end();
      });
      return;
    }
    res.writeHead(404);
    res.end();
  });

  try {
    // inspect
    const insp = runPy(UPLOAD_PY, ["inspect", sampleFile]);
    assert.equal(insp.status, 0, insp.stderr);
    const inspJson = JSON.parse(insp.stdout);
    assert.equal(inspJson.ok, true);
    assert.equal(inspJson.file_size, sampleBytes.length);
    assert.equal(inspJson.sha256, expectedSha);

    // Reject symlinks on both inspect and put
    const symlinkFile = path.join(tmpRoot, "sample-link.txt");
    fs.symlinkSync(sampleFile, symlinkFile);
    const failSymlinkInspect = runPy(UPLOAD_PY, ["inspect", symlinkFile]);
    assert.notEqual(failSymlinkInspect.status, 0);
    assert.match(failSymlinkInspect.stderr, /symlink/i);

    const symlinkPrep = path.join(tmpRoot, "symlink-prep.json");
    fs.writeFileSync(symlinkPrep, JSON.stringify({ upload_url: `${srv.baseUrl}/upload` }));
    const failSymlinkPut = runPy(UPLOAD_PY, ["put", symlinkPrep, symlinkFile, "--allow-localhost-http"], {
      OMNIMUX_TEST_ALLOW_LOCALHOST: "1",
    });
    assert.notEqual(failSymlinkPut.status, 0);
    assert.match(failSymlinkPut.stderr, /symlink/i);

    // Reject plain http:// without test opt-in
    const httpPrep = path.join(tmpRoot, "http.json");
    fs.writeFileSync(httpPrep, JSON.stringify({ upload_url: `${srv.baseUrl}/upload` }));
    const failHttp = runPy(UPLOAD_PY, ["put", httpPrep, sampleFile]);
    assert.notEqual(failHttp.status, 0);
    assert.match(failHttp.stderr, /https:\/\//);

    // Reject loopback https without opt-in
    const ssrfPrep = path.join(tmpRoot, "ssrf.json");
    fs.writeFileSync(ssrfPrep, JSON.stringify({ upload_url: "https://127.0.0.1/upload" }));
    const failSsrf = runPy(UPLOAD_PY, ["put", ssrfPrep, sampleFile]);
    assert.notEqual(failSsrf.status, 0);
    assert.match(failSsrf.stderr, /non-global IP/);

    // Reject --allow-localhost-http when env var OMNIMUX_TEST_ALLOW_LOCALHOST != 1
    const failEnvGate = runPy(UPLOAD_PY, ["put", httpPrep, sampleFile, "--allow-localhost-http"], {
      OMNIMUX_TEST_ALLOW_LOCALHOST: "0",
    });
    assert.notEqual(failEnvGate.status, 0);

    // Reject expired ticket
    const expiredPrep = path.join(tmpRoot, "expired.json");
    fs.writeFileSync(
      expiredPrep,
      JSON.stringify({ upload_url: `${srv.baseUrl}/upload`, expires_at: "2020-01-01T00:00:00Z" })
    );
    const failExp = runPy(UPLOAD_PY, ["put", expiredPrep, sampleFile, "--allow-localhost-http"], {
      OMNIMUX_TEST_ALLOW_LOCALHOST: "1",
    });
    assert.notEqual(failExp.status, 0);
    assert.match(failExp.stderr, /expired/);

    // Refuse HTTP 302 redirect
    const redirPrep = path.join(tmpRoot, "redir.json");
    fs.writeFileSync(redirPrep, JSON.stringify({ upload_url: `${srv.baseUrl}/redirect` }));
    const failRedir = await runPyAsync(
      UPLOAD_PY,
      ["put", redirPrep, sampleFile, "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.notEqual(failRedir.status, 0);
    assert.equal(redirectFollowed, false);
    assert.match(failRedir.stderr, /redirect/i);

    // Valid upload strips sensitive headers
    const okPrep = path.join(tmpRoot, "ok.json");
    fs.writeFileSync(
      okPrep,
      JSON.stringify({
        data: {
          upload_url: `${srv.baseUrl}/upload`,
          method: "PUT",
          headers: {
            Authorization: "Bearer super-secret",
            Cookie: "session=secret",
            "Proxy-Authorization": "Basic secret",
            "X-Custom-Signed": "ok",
          },
          expires_at: "2099-01-01T00:00:00Z",
        },
      })
    );
    const okRes = await runPyAsync(
      UPLOAD_PY,
      ["put", okPrep, sampleFile, "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.equal(okRes.status, 0, okRes.stderr);
    const okJson = JSON.parse(okRes.stdout);
    assert.equal(okJson.ok, true);
    assert.equal(okJson.bytes_uploaded, sampleBytes.length);
    assert.equal(receivedPut.body, "hello omnimux video payload");
    assert.equal(receivedPut.headers.authorization, undefined);
    assert.equal(receivedPut.headers.cookie, undefined);
    assert.equal(receivedPut.headers["proxy-authorization"], undefined);
    assert.equal(receivedPut.headers["x-custom-signed"], "ok");

    // Real gateway dto.FilePresignResponse schema: upload_method + upload_headers
    receivedPut = null;
    const gwPrep = path.join(tmpRoot, "gateway-presign.json");
    fs.writeFileSync(
      gwPrep,
      JSON.stringify({
        data: {
          upload_url: `${srv.baseUrl}/upload`,
          upload_method: "PUT",
          upload_headers: {
            "If-None-Match": "*",
            "Content-Disposition": 'attachment; filename="clip.txt"',
            Host: "spoofed.invalid",
            Authorization: "Bearer leaked-token",
            "Content-Length": "999999",
          },
          expires_at: "2099-01-01T00:00:00Z",
        },
      })
    );
    const gwRes = await runPyAsync(
      UPLOAD_PY,
      ["put", gwPrep, sampleFile, "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.equal(gwRes.status, 0, gwRes.stderr);
    assert.equal(receivedPut.headers["if-none-match"], "*");
    assert.equal(receivedPut.headers["content-disposition"], 'attachment; filename="clip.txt"');
    assert.equal(receivedPut.headers["content-length"], String(sampleBytes.length));
    assert.notEqual(receivedPut.headers.host, "spoofed.invalid");
    assert.equal(receivedPut.headers.authorization, undefined);
  } finally {
    await srv.close();
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("download_omnimux_results.py prevents traversal/SSRF/oversize, deduplicates collisions, and writes atomically", async () => {
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-py-dl-"));
  const srv = await startHttpServer((req, res) => {
    if (req.url === "/a/clip.mp4") {
      res.writeHead(200, { "Content-Type": "video/mp4", "Content-Length": "7" });
      res.end("video-1");
      return;
    }
    if (req.url === "/b/clip.mp4") {
      res.writeHead(302, { Location: "/redirected/clip.mp4" });
      res.end();
      return;
    }
    if (req.url === "/redirected/clip.mp4") {
      res.writeHead(200, { "Content-Type": "video/mp4", "Content-Length": "7" });
      res.end("video-2");
      return;
    }
    if (req.url === "/large.bin") {
      res.writeHead(200, { "Content-Length": "500" });
      res.end("x".repeat(500));
      return;
    }
    if (req.url === "/video-gen.mp4") {
      res.writeHead(200, { "Content-Type": "video/mp4", "Content-Length": "9" });
      res.end("video-gen");
      return;
    }
    if (req.url === "/legacy-gen.mp4") {
      res.writeHead(200, { "Content-Type": "video/mp4", "Content-Length": "10" });
      res.end("legacy-gen");
      return;
    }
    res.writeHead(404);
    res.end();
  });

  try {
    const resJson = path.join(tmpRoot, "result.json");
    fs.writeFileSync(
      resJson,
      JSON.stringify({
        data: {
          task_id: "task-abc-123",
          artifacts: [
            { url: `${srv.baseUrl}/a/clip.mp4` },
            { url: `${srv.baseUrl}/b/clip.mp4` },
          ],
        },
      })
    );

    // Reject path traversal task_id
    const travFail = await runPyAsync(
      DOWNLOAD_PY,
      [resJson, "--out-dir", tmpRoot, "--task-id", "../escape", "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.notEqual(travFail.status, 0);
    assert.match(travFail.stderr, /invalid path segment/);

    // Reject http:// without opt-in
    const httpFail = runPy(DOWNLOAD_PY, [resJson, "--out-dir", tmpRoot]);
    assert.notEqual(httpFail.status, 0);
    assert.match(httpFail.stderr, /https:\/\//);

    // Reject oversized stream via --max-bytes
    const bigJson = path.join(tmpRoot, "big.json");
    fs.writeFileSync(bigJson, JSON.stringify({ task_id: "big-1", url: `${srv.baseUrl}/large.bin` }));
    const bigFail = await runPyAsync(
      DOWNLOAD_PY,
      [bigJson, "--out-dir", tmpRoot, "--max-bytes", "64", "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.notEqual(bigFail.status, 0);
    assert.match(bigFail.stderr, /exceeds max/);

    // Valid download with redirect + duplicate filename deduplication
    const outDir = path.join(tmpRoot, "out");
    const dlOk = await runPyAsync(
      DOWNLOAD_PY,
      [resJson, "--out-dir", outDir, "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.equal(dlOk.status, 0, dlOk.stderr);
    const dlData = JSON.parse(dlOk.stdout);
    assert.equal(dlData.ok, true);
    assert.equal(dlData.files.length, 2);
    const names = dlData.files.map((f) => path.basename(f.path)).sort();
    assert.deepEqual(names, ["clip.mp4", "clip_2.mp4"]);
    assert.equal(fs.readFileSync(path.join(dlData.output_dir, "clip.mp4"), "utf8"), "video-1");
    assert.equal(fs.readFileSync(path.join(dlData.output_dir, "clip_2.mp4"), "utf8"), "video-2");
    const leftoverParts = fs.readdirSync(dlData.output_dir).filter((n) => n.endsWith(".part"));
    assert.deepEqual(leftoverParts, []);

    // Real video_task TaskModel2Dto scalar fallbacks: result_url & legacy_content_url
    const videoTaskJson = path.join(tmpRoot, "video-task.json");
    fs.writeFileSync(
      videoTaskJson,
      JSON.stringify({
        data: {
          task_id: "vid-task-1",
          status: "succeeded",
          result_url: `${srv.baseUrl}/video-gen.mp4`,
        },
      })
    );
    const vidDl = await runPyAsync(
      DOWNLOAD_PY,
      [videoTaskJson, "--out-dir", outDir, "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.equal(vidDl.status, 0, vidDl.stderr);
    const vidData = JSON.parse(vidDl.stdout);
    assert.equal(fs.readFileSync(vidData.files[0].path, "utf8"), "video-gen");

    const legacyTaskJson = path.join(tmpRoot, "legacy-task.json");
    fs.writeFileSync(
      legacyTaskJson,
      JSON.stringify({
        data: {
          task_id: "legacy-task-1",
          legacy_content_url: `${srv.baseUrl}/legacy-gen.mp4`,
        },
      })
    );
    const legDl = await runPyAsync(
      DOWNLOAD_PY,
      [legacyTaskJson, "--out-dir", outDir, "--allow-localhost-http"],
      { OMNIMUX_TEST_ALLOW_LOCALHOST: "1" }
    );
    assert.equal(legDl.status, 0, legDl.stderr);
    const legData = JSON.parse(legDl.stdout);
    assert.equal(fs.readFileSync(legData.files[0].path, "utf8"), "legacy-gen");
  } finally {
    await srv.close();
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("embedded core skill bundle works offline when forced and still fails closed on bad OMNIMUX_SKILL_SOURCE", () => {
  const chk = spawnSync("node", [BUILD_EMBEDDED, "--check"], { encoding: "utf8" });
  assert.equal(chk.status, 0, chk.stderr);

  const skillLib = require("../src/lib/skill");
  const prevForce = process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS;
  delete process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS;
  try {
    assert.equal(skillLib.resolvePackageSkillRoot({ argv: ["bun", "/$bunfs/root/bin.js"] }).source, "embedded");
    assert.equal(skillLib.resolvePackageSkillRoot({ argv: ["bun.exe", "B:/~BUN/root/bin.js"] }).source, "embedded");
  } finally {
    if (prevForce !== undefined) process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS = prevForce;
  }

  const sb = makeSandbox();
  try {
    const embEnv = { OMNIMUX_FORCE_EMBEDDED_SKILLS: "1" };

    const st = runCli(sb, ["skill", "status"], embEnv);
    assert.equal(st.status, 0, st.stderr);
    const stJson = JSON.parse(st.stdout);
    assert.equal(stJson.data.package_skill.source, "embedded");
    assert.equal(stJson.data.package_skill.embedded, undefined);
    assert.equal(stJson.data.catalog.length, 1);
    assert.equal(stJson.data.catalog[0].id, "omnimux");

    const rd = runCli(sb, ["skill", "read", "omnimux"], embEnv);
    assert.equal(rd.status, 0, rd.stderr);
    const rdJson = JSON.parse(rd.stdout);
    assert.equal(rdJson.data.skill_id, "omnimux");
    assert.match(rdJson.data.content, /OmniMux/);

    const inst = runCli(sb, ["skill", "install", "--user", "--only", "omnimux"], embEnv);
    assert.equal(inst.status, 0, inst.stderr);
    const installedSkillMd = path.join(sb.home, ".agents", "skills", "omnimux", "SKILL.md");
    assert.ok(fs.existsSync(installedSkillMd), "embedded core skill should install SKILL.md");

    const doc = runCli(sb, ["doctor", "--offline"], embEnv);
    assert.equal(doc.status, 0, doc.stderr);
    const docJson = JSON.parse(doc.stdout);
    const skCheck = docJson.data.checks.find((c) => c.id === "skills");
    assert.equal(skCheck.status, "pass");
    assert.equal(skCheck.details.package_skill_source, "embedded");

    const sc = runCli(sb, ["setup", "check"], embEnv);
    assert.equal(sc.status, 0, sc.stderr);
    const scJson = JSON.parse(sc.stdout);
    assert.equal(scJson.data.skills.package_available, true);
    assert.equal(scJson.data.skills.package_source, "embedded");

    // Explicit invalid OMNIMUX_SKILL_SOURCE must STILL fail closed (exit 2)
    const badSrc = runCli(sb, ["skill", "install", "--user"], {
      OMNIMUX_FORCE_EMBEDDED_SKILLS: "1",
      OMNIMUX_SKILL_SOURCE: path.join(sb.root, "missing-skills-dir"),
    });
    assert.equal(badSrc.status, 2);
  } finally {
    fs.rmSync(sb.root, { recursive: true, force: true });
  }
});

test("setup --transport http, --toolsets validation, mcp remote --check, and doctor remote_mcp", async () => {
  const sb = makeSandbox();
  let serveDiscovery = true;
  const gw = await startHttpServer((req, res) => {
    if (req.url === "/api/status") {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ success: true, data: { system_name: "OmniMux" } }));
      return;
    }
    if (serveDiscovery && req.url === "/.well-known/oauth-protected-resource/api/mcp") {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify({
          resource: `${gw.baseUrl}/api/mcp`,
          authorization_servers: [gw.baseUrl],
          scopes_supported: ["mcp:read", "mcp:media"],
        })
      );
      return;
    }
    if (serveDiscovery && req.url === "/.well-known/oauth-authorization-server") {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify({
          issuer: gw.baseUrl,
          authorization_endpoint: `${gw.baseUrl}/oauth/consent`,
          token_endpoint: `${gw.baseUrl}/api/oauth2/token`,
          registration_endpoint: `${gw.baseUrl}/api/oauth2/register`,
          code_challenge_methods_supported: ["S256"],
        })
      );
      return;
    }
    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ success: false }));
  });

  try {
    // All hosts with --transport http --toolsets account,media --dry-run
    const expectedUrl = "https://gw.example.com/api/mcp?toolsets=account,media";
    for (const host of ["claude", "codex", "cursor", "workbuddy", "antigravity", "generic"]) {
      const r = runCli(sb, [
        "setup",
        "--host",
        host,
        "--transport",
        "http",
        "--toolsets",
        "account,media",
        "--base-url",
        "https://gw.example.com",
        "--dry-run",
      ]);
      assert.equal(r.status, 0, `${host} failed: ${r.stderr}`);
      const env = JSON.parse(r.stdout);
      assert.equal(env.data.transport, "http");
      assert.deepEqual(env.data.toolsets, ["account", "media"]);
      assert.equal(env.data.mcp_server.url, expectedUrl);
      if (host === "cursor") {
        assert.equal(env.data.mcp_server.type, undefined);
      } else {
        assert.equal(env.data.mcp_server.type, "http");
      }
      if (host === "codex") {
        assert.match(env.data.toml_snippet, /url = "https:\/\/gw\.example\.com\/api\/mcp\?toolsets=account,media"/);
      }
      if (host === "claude") {
        assert.deepEqual(env.data.command.args, [
          "mcp",
          "add",
          "--transport",
          "http",
          "-s",
          "user",
          "omnimux",
          expectedUrl,
        ]);
      }
    }

    // Stdio --toolsets & --surface options
    const stdioSlice = runCli(sb, [
      "setup",
      "--host",
      "workbuddy",
      "--toolsets",
      "research,assets",
      "--surface",
      "curated",
      "--dry-run",
    ]);
    assert.equal(stdioSlice.status, 0, stdioSlice.stderr);
    const stdioSliceJson = JSON.parse(stdioSlice.stdout);
    assert.equal(stdioSliceJson.data.surface, "curated");
    assert.deepEqual(stdioSliceJson.data.toolsets, ["research", "assets"]);
    assert.ok(stdioSliceJson.data.mcp_server.args.includes("--toolsets"));
    assert.ok(stdioSliceJson.data.mcp_server.args.includes("research,assets"));
    assert.equal(stdioSliceJson.data.mcp_server.args.includes("--surface"), false);

    const stdioFull = runCli(sb, [
      "setup",
      "--host",
      "workbuddy",
      "--surface",
      "full",
      "--dry-run",
    ]);
    assert.equal(stdioFull.status, 0, stdioFull.stderr);
    const stdioFullJson = JSON.parse(stdioFull.stdout);
    assert.equal(stdioFullJson.data.surface, "full");
    assert.ok(stdioFullJson.data.mcp_server.args.includes("--surface"));
    assert.ok(stdioFullJson.data.mcp_server.args.includes("full"));

    // Invalid flag combinations -> exit 3 usage error
    for (const badArgs of [
      ["setup", "--host", "claude", "--transport", "http", "--read-only", "--base-url", "https://gw.example.com", "--dry-run"],
      ["setup", "--host", "claude", "--transport", "http", "--surface", "full", "--base-url", "https://gw.example.com", "--dry-run"],
      ["setup", "--host", "claude", "--transport", "stdio", "--surface", "bogus", "--dry-run"],
      ["setup", "--host", "claude", "--transport", "stdio", "--toolsets", "bogus", "--dry-run"],
      ["setup", "--host", "claude", "--transport", "websocket", "--dry-run"],
      ["setup", "--host", "claude", "--transport=", "--dry-run"],
      ["setup", "--host", "claude", "--transport", "http", "--toolsets", "bogus", "--base-url", "https://gw.example.com", "--dry-run"],
      ["setup", "--host", "claude", "--transport", "http", "--toolsets=", "--base-url", "https://gw.example.com", "--dry-run"],
    ]) {
      const bad = runCli(sb, badArgs);
      assert.equal(bad.status, 3, `expected exit 3 for ${badArgs.join(" ")}, got ${bad.status}: ${bad.stderr}`);
    }

    // mcp remote --check ready=true vs ready=false
    const remOk = await runCliAsync(sb, [
      "mcp",
      "remote",
      "--toolsets",
      "account,media",
      "--check",
      "--base-url",
      gw.baseUrl,
    ]);
    assert.equal(remOk.status, 0, remOk.stderr);
    const remOkJson = JSON.parse(remOk.stdout);
    assert.equal(remOkJson.meta.command, "mcp.remote");
    assert.equal(remOkJson.data.ready, true);
    assert.equal(remOkJson.data.discovery.pkce_s256, true);
    assert.equal(remOkJson.data.endpoint, `${gw.baseUrl}/api/mcp?toolsets=account,media`);

    // doctor remote_mcp pass when discovery present
    const docPass = await runCliAsync(sb, ["doctor", "--base-url", gw.baseUrl]);
    assert.equal(docPass.status, 0, docPass.stderr);
    const docPassJson = JSON.parse(docPass.stdout);
    assert.equal(docPassJson.data.healthy, true);
    assert.equal(docPassJson.data.checks.find((c) => c.id === "remote_mcp").status, "pass");

    // 404 discovery -> mcp remote ready=false, doctor remote_mcp=warn while healthy=true
    serveDiscovery = false;
    const remWarn = await runCliAsync(sb, ["mcp", "remote", "--check", "--base-url", gw.baseUrl]);
    assert.equal(remWarn.status, 0, remWarn.stderr);
    assert.equal(JSON.parse(remWarn.stdout).data.ready, false);

    const docWarn = await runCliAsync(sb, ["doctor", "--base-url", gw.baseUrl]);
    assert.equal(docWarn.status, 0, docWarn.stderr);
    const docWarnJson = JSON.parse(docWarn.stdout);
    assert.equal(docWarnJson.data.healthy, true);
    assert.equal(docWarnJson.data.checks.find((c) => c.id === "remote_mcp").status, "warn");

    const docOff = runCli(sb, ["doctor", "--offline"]);
    assert.equal(docOff.status, 0, docOff.stderr);
    assert.equal(JSON.parse(docOff.stdout).data.checks.find((c) => c.id === "remote_mcp").status, "skipped");
  } finally {
    await gw.close();
    fs.rmSync(sb.root, { recursive: true, force: true });
  }
});

test("mcp serve negotiates 2025-11-25 and 2025-06-18 protocol versions and serves embedded skills when forced", async () => {
  const { createMcpRequestHandler } = require("../src/lib/mcp-server");
  const prevForce = process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS;
  process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS = "1";
  try {
    const handler = createMcpRequestHandler({ readOnly: true });
    const init1 = await handler({
      jsonrpc: "2.0",
      id: 1,
      method: "initialize",
      params: { protocolVersion: "2025-11-25", capabilities: {} },
    });
    assert.equal(init1.result.protocolVersion, "2025-11-25");

    const init2 = await handler({
      jsonrpc: "2.0",
      id: 2,
      method: "initialize",
      params: { protocolVersion: "2025-06-18", capabilities: {} },
    });
    assert.equal(init2.result.protocolVersion, "2025-06-18");

    const listRes = await handler({ jsonrpc: "2.0", id: 3, method: "resources/list", params: {} });
    assert.ok(listRes.result.resources.some((r) => r.uri === "omnimux://skills/omnimux"));

    const readRes = await handler({
      jsonrpc: "2.0",
      id: 4,
      method: "resources/read",
      params: { uri: "omnimux://skills/omnimux" },
    });
    assert.match(readRes.result.contents[0].text, /OmniMux/);
  } finally {
    if (prevForce === undefined) {
      delete process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS;
    } else {
      process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS = prevForce;
    }
  }
});

test("business methodology SKILL.md files contain no direct omnimux CLI subcommand invocations", () => {
  const skillDir = path.join(CLI_ROOT, "skill");
  const manifest = JSON.parse(fs.readFileSync(path.join(skillDir, "manifest.json"), "utf8"));
  const directCliRe =
    /\bomnimux\s+(?:tokens|run|read|login|doctor|setup|mcp|skill|discover|inspect|influencer|research|social|wallet|files|runs)\b/g;

  const businessSkills = (manifest.skills || []).filter(
    (entry) => entry && entry.id && !String(entry.id).startsWith("omnimux")
  );
  assert.ok(businessSkills.length >= 16, `expected >=16 methodology skills, got ${businessSkills.length}`);

  for (const entry of businessSkills) {
    const skillMdPath = path.join(skillDir, entry.path, "SKILL.md");
    const content = fs.readFileSync(skillMdPath, "utf8");
    const matches = [...content.matchAll(directCliRe)].map((m) => m[0]);
    assert.deepEqual(
      matches,
      [],
      `${entry.id}/SKILL.md must stay runtime-agnostic (found CLI invocations: ${matches.join(", ")})`
    );
  }
});

test("buildPluginPackage PLUGIN-SHA256SUMS matches omnimux-plugins.zip and every staged file", async () => {
  const { buildPluginPackage } = await import(BUILD_PLUGINS);
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-plugin-sums-"));
  try {
    const res = buildPluginPackage({
      outDir: tmpRoot,
      baseUrl: "https://gw.example.com",
      includeSkills: "none",
    });
    const sumLines = fs
      .readFileSync(res.sumsPath, "utf8")
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);

    assert.equal(sumLines.length, res.fileCount + 1, "expected checksum for zip plus every staged file");

    for (const line of sumLines) {
      const m = line.match(/^([0-9a-f]{64})  (.+)$/);
      assert.ok(m, `malformed checksum line: ${line}`);
      const [, expectedHex, relPath] = m;
      const diskPath = path.resolve(res.outDir, relPath);
      assert.ok(diskPath.startsWith(path.resolve(res.outDir) + path.sep), `unsafe checksum path: ${relPath}`);
      assert.ok(fs.existsSync(diskPath), `missing checksummed artifact: ${relPath}`);
      const actualHex = crypto.createHash("sha256").update(fs.readFileSync(diskPath)).digest("hex");
      assert.equal(actualHex, expectedHex, `SHA-256 mismatch for ${relPath}`);
    }
  } finally {
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});
