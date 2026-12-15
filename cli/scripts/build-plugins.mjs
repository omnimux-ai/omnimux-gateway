#!/usr/bin/env node
/**
 * Build portable multi-host OmniMux agent plugin packages (`omnimux-plugins.zip`)
 * aligning with agent-plugins.org 1.0.0, Claude Code, Codex, and Cursor specs.
 *
 * Single methodology truth:
 * - Default `--include-skills none` builds a compact (< 200 KB) package containing
 *   only the `omnimux-mcp` hub skill + sandboxed Python media transfer helpers + host manifests.
 * - `--include-skills core|all` reads methodology skills from `cli/skill/<id>/`
 *   (excluding CLI hub `omnimux`), strips `OMNIMUX.md`, and places `OMNIMUX-MCP.md` inside
 *   each copied skill without duplicating SKILL.md source of truth.
 *
 * Usage:
 *   node cli/scripts/build-plugins.mjs [--out-dir <dir>] [--base-url <url>] [--include-skills none|core|all]
 */

import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import zlib from "node:zlib";

const CORE_MAX_ZIP_BYTES = 204800; // 200 KB hard ceiling for --include-skills none
const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const CLI_ROOT = path.resolve(__dirname, "..");

function parseArgs(argv) {
  const out = {
    outDir: path.join(CLI_ROOT, "dist", "plugins"),
    baseUrl: "https://omnimux.ai",
    includeSkills: "none",
  };
  for (let i = 0; i < argv.length; i += 1) {
    const a = String(argv[i]);
    if (a === "--out-dir" && i + 1 < argv.length) {
      out.outDir = path.resolve(argv[++i]);
    } else if (a.startsWith("--out-dir=")) {
      out.outDir = path.resolve(a.slice("--out-dir=".length));
    } else if (a === "--base-url" && i + 1 < argv.length) {
      out.baseUrl = String(argv[++i]).replace(/\/+$/, "");
    } else if (a.startsWith("--base-url=")) {
      out.baseUrl = a.slice("--base-url=".length).replace(/\/+$/, "");
    } else if (a === "--include-skills" && i + 1 < argv.length) {
      out.includeSkills = String(argv[++i]).trim().toLowerCase();
    } else if (a.startsWith("--include-skills=")) {
      out.includeSkills = a.slice("--include-skills=".length).trim().toLowerCase();
    } else {
      throw new Error(`unknown argument: ${a}`);
    }
  }
  if (!["none", "core", "all"].includes(out.includeSkills)) {
    throw new Error(`--include-skills must be none, core, or all (got ${out.includeSkills})`);
  }
  if (!/^https?:\/\//i.test(out.baseUrl)) {
    throw new Error(`--base-url must be http:// or https:// (got ${out.baseUrl})`);
  }
  return out;
}

// Pure-JS deterministic ZIP builder (zero external dependencies)
const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n += 1) {
    let c = n;
    for (let k = 0; k < 8; k += 1) {
      c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i += 1) {
    c = CRC_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function buildDeterministicZip(entries) {
  const localChunks = [];
  const centralChunks = [];
  let offset = 0;
  // Deterministic DOS timestamp: 2026-01-01 00:00:00
  const dosTime = 0x0000;
  const dosDate = 0x5c21;

  for (const entry of entries) {
    const nameBuf = Buffer.from(entry.zipPath, "utf8");
    const raw = entry.data;
    const crc = crc32(raw);
    const compressed = zlib.deflateRawSync(raw, { level: 9 });
    const useDeflate = compressed.length < raw.length;
    const method = useDeflate ? 8 : 0;
    const body = useDeflate ? compressed : raw;

    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0x0800, 6); // UTF-8
    local.writeUInt16LE(method, 8);
    local.writeUInt16LE(dosTime, 10);
    local.writeUInt16LE(dosDate, 12);
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(raw.length, 22);
    local.writeUInt16LE(nameBuf.length, 26);
    local.writeUInt16LE(0, 28);
    localChunks.push(local, nameBuf, body);

    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE((3 << 8) | 20, 4); // Unix + v2.0
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x0800, 8);
    central.writeUInt16LE(method, 10);
    central.writeUInt16LE(dosTime, 12);
    central.writeUInt16LE(dosDate, 14);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(body.length, 20);
    central.writeUInt32LE(raw.length, 24);
    central.writeUInt16LE(nameBuf.length, 28);
    central.writeUInt16LE(0, 30);
    central.writeUInt16LE(0, 32);
    central.writeUInt16LE(0, 34);
    central.writeUInt16LE(0, 36);
    central.writeUInt32LE((entry.mode << 16) >>> 0, 38);
    central.writeUInt32LE(offset >>> 0, 42);
    centralChunks.push(central, nameBuf);

    offset += 30 + nameBuf.length + body.length;
  }

  const centralDir = Buffer.concat(centralChunks);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(0, 4);
  eocd.writeUInt16LE(0, 6);
  eocd.writeUInt16LE(entries.length, 8);
  eocd.writeUInt16LE(entries.length, 10);
  eocd.writeUInt32LE(centralDir.length, 12);
  eocd.writeUInt32LE(offset >>> 0, 16);
  eocd.writeUInt16LE(0, 20);

  return Buffer.concat([...localChunks, centralDir, eocd]);
}

function collectFilesSorted(rootDir, baseDir = rootDir) {
  const out = [];
  for (const name of fs.readdirSync(rootDir).sort()) {
    const abs = path.join(rootDir, name);
    const st = fs.statSync(abs);
    if (st.isDirectory()) {
      out.push(...collectFilesSorted(abs, baseDir));
    } else if (st.isFile()) {
      const rel = path.relative(baseDir, abs).replace(/\\/g, "/");
      out.push({
        zipPath: `omnimux/${rel}`,
        data: fs.readFileSync(abs),
        mode: (st.mode & 0o111) ? 0o100755 : 0o100644,
      });
    }
  }
  return out;
}

function copyFilteredSkillDir(srcDir, destDir, adapterText) {
  fs.mkdirSync(destDir, { recursive: true });
  for (const ent of fs.readdirSync(srcDir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    if (ent.name === "OMNIMUX.md" || ent.name.startsWith(".")) continue;
    const from = path.join(srcDir, ent.name);
    const to = path.join(destDir, ent.name);
    if (ent.isDirectory()) {
      copyFilteredSkillDir(from, to, null);
    } else if (ent.isFile()) {
      fs.copyFileSync(from, to);
    }
  }
  if (adapterText !== null) {
    fs.writeFileSync(path.join(destDir, "OMNIMUX-MCP.md"), adapterText, "utf8");
  }
}

export function buildPluginPackage({ outDir, baseUrl, includeSkills }) {
  const pkg = JSON.parse(fs.readFileSync(path.join(CLI_ROOT, "package.json"), "utf8"));
  const version = String(pkg.version || "0.7.0");
  const mcpUrl = `${baseUrl}/api/mcp`;

  const stageRoot = path.join(outDir, "omnimux");
  fs.rmSync(stageRoot, { recursive: true, force: true });
  fs.mkdirSync(stageRoot, { recursive: true });

  const mcpAgentPluginsJson = {
    $schema: "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json",
    mcpServers: {
      omnimux: {
        type: "streamable-http",
        url: mcpUrl,
      },
    },
  };
  const mcpStandardJson = {
    mcpServers: {
      omnimux: {
        type: "http",
        url: mcpUrl,
      },
    },
  };
  const sharedMeta = {
    name: "omnimux",
    version,
    description:
      "OmniMux AI Content Commerce & Unified Model Gateway (pay-per-generation credits, 1 USD = 10 credits).",
    author: {
      name: "OmniMux",
      url: baseUrl,
    },
    homepage: `${baseUrl}/mcp`,
    repository: "https://github.com/omnimux-ai/omnimux-gateway",
    license: "AGPL-3.0",
    keywords: ["omnimux", "mcp", "ai-gateway", "video", "influencer", "research"],
    skills: "./skills/",
    mcpServers: "./.mcp.json",
  };
  const openaiManifest = {
    ...sharedMeta,
    interface: {
      displayName: "OmniMux",
      shortDescription: "AI Content Commerce & Model Gateway",
      longDescription:
        "Connect to OmniMux remote Streamable HTTP MCP with OAuth 2.1, estimate costs before runs, generate AI influencer media, run multi-platform creator research, and upload TikTok inbox drafts.",
      developerName: "OmniMux",
      category: "Creative & Productivity",
      capabilities: ["Interactive", "Write"],
      websiteURL: `${baseUrl}/mcp`,
      privacyPolicyURL: `${baseUrl}/privacy`,
      termsOfServiceURL: `${baseUrl}/terms`,
      defaultPrompt: [
        "Check my OmniMux credit balance and list available video models.",
        "Estimate the cost of an AI influencer portrait before generating it.",
        "Search trending TikTok hooks for a product idea (dry-run estimate first).",
      ],
      logo: "./assets/icon.svg",
    },
  };

  fs.writeFileSync(path.join(stageRoot, "mcp.json"), JSON.stringify(mcpAgentPluginsJson, null, 2) + "\n", "utf8");
  fs.writeFileSync(path.join(stageRoot, ".mcp.json"), JSON.stringify(mcpStandardJson, null, 2) + "\n", "utf8");
  fs.writeFileSync(path.join(stageRoot, "plugin.json"), JSON.stringify(openaiManifest, null, 2) + "\n", "utf8");

  for (const hostDir of [".claude-plugin", ".codex-plugin", ".cursor-plugin"]) {
    const dir = path.join(stageRoot, hostDir);
    fs.mkdirSync(dir, { recursive: true });
    const hostManifest = hostDir === ".codex-plugin" ? openaiManifest : sharedMeta;
    fs.writeFileSync(path.join(dir, "plugin.json"), JSON.stringify(hostManifest, null, 2) + "\n", "utf8");
  }

  // Copy icon asset and MCP hub skill + Python stdlib helpers
  fs.mkdirSync(path.join(stageRoot, "assets"), { recursive: true });
  fs.copyFileSync(path.join(CLI_ROOT, "plugin", "assets", "icon.svg"), path.join(stageRoot, "assets", "icon.svg"));

  const hubDest = path.join(stageRoot, "skills", "omnimux-mcp");
  const scriptsDest = path.join(hubDest, "scripts");
  fs.mkdirSync(scriptsDest, { recursive: true });
  fs.copyFileSync(path.join(CLI_ROOT, "plugin", "omnimux-mcp", "SKILL.md"), path.join(hubDest, "SKILL.md"));
  for (const pyName of ["upload_omnimux_file.py", "download_omnimux_results.py"]) {
    const dst = path.join(scriptsDest, pyName);
    fs.copyFileSync(path.join(CLI_ROOT, "plugin", "omnimux-mcp", "scripts", pyName), dst);
    fs.chmodSync(dst, 0o755);
  }

  if (includeSkills !== "none") {
    const skillManifest = JSON.parse(fs.readFileSync(path.join(CLI_ROOT, "skill", "manifest.json"), "utf8"));
    const adapterText = fs.readFileSync(path.join(CLI_ROOT, "plugin", "omnimux-mcp", "OMNIMUX-MCP.md"), "utf8");
    for (const entry of skillManifest.skills || []) {
      if (!entry || entry.id === "omnimux") continue;
      if (includeSkills === "core" && entry.tier !== "core") continue;
      const srcDir = path.join(CLI_ROOT, "skill", entry.path);
      if (!fs.existsSync(path.join(srcDir, "SKILL.md"))) continue;
      copyFilteredSkillDir(srcDir, path.join(stageRoot, "skills", entry.id), adapterText);
    }
  }

  const entries = collectFilesSorted(stageRoot);
  const zipBuf = buildDeterministicZip(entries);
  if (includeSkills === "none" && zipBuf.length >= CORE_MAX_ZIP_BYTES) {
    throw new Error(`portable core plugin zip (${zipBuf.length} bytes) exceeds 200 KB limit`);
  }

  fs.mkdirSync(outDir, { recursive: true });
  const zipPath = path.join(outDir, "omnimux-plugins.zip");
  fs.writeFileSync(zipPath, zipBuf);

  const zipSha = crypto.createHash("sha256").update(zipBuf).digest("hex");
  const sumLines = [`${zipSha}  omnimux-plugins.zip`];
  for (const ent of entries) {
    const sha = crypto.createHash("sha256").update(ent.data).digest("hex");
    sumLines.push(`${sha}  ${ent.zipPath}`);
  }
  const sumsPath = path.join(outDir, "PLUGIN-SHA256SUMS");
  fs.writeFileSync(sumsPath, sumLines.join("\n") + "\n", "utf8");

  return {
    outDir,
    stageRoot,
    zipPath,
    sumsPath,
    zipBytes: zipBuf.length,
    zipSha256: zipSha,
    fileCount: entries.length,
    includeSkills,
  };
}

if (process.argv[1] && path.resolve(process.argv[1]) === __filename) {
  const args = parseArgs(process.argv.slice(2));
  const res = buildPluginPackage(args);
  console.log(JSON.stringify(res, null, 2));
}
