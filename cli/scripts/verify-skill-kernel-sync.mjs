#!/usr/bin/env node
/**
 * Verify shared skill kernel files against `cli/skill/kernel-checksums.json`,
 * optionally updating hashes (`--write`) or comparing directly against a sibling
 * `omnimux-client` checkout (`--against <repo-root>`).
 *
 * Usage:
 *   node cli/scripts/verify-skill-kernel-sync.mjs
 *   node cli/scripts/verify-skill-kernel-sync.mjs --write
 *   node cli/scripts/verify-skill-kernel-sync.mjs --against /path/to/omnimux-client
 */

import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const CLI_ROOT = path.resolve(__dirname, "..");
export const DEFAULT_SKILL_ROOT = path.join(CLI_ROOT, "skill");
export const DEFAULT_MANIFEST_PATH = path.join(DEFAULT_SKILL_ROOT, "kernel-checksums.json");
const PEER_MANIFEST_REL = path.join("plugins", "plugins", "omnimux-market", "catalog", "kernel-checksums.json");
const PEER_SKILLS_REL = path.join("plugins", "plugins", "omnimux-market", "catalog", "skills");

export function sha256Normalized(filePath) {
  const raw = fs.readFileSync(filePath, "utf8").replace(/\r\n/g, "\n");
  return crypto.createHash("sha256").update(raw, "utf8").digest("hex");
}

function readJson(filePath) {
  return JSON.parse(fs.readFileSync(filePath, "utf8"));
}

function assertSafeRelativePath(rel) {
  if (typeof rel !== "string" || !rel.trim() || path.isAbsolute(rel) || rel.split(/[\\/]/).includes("..")) {
    throw new Error(`unsafe relative path in kernel-checksums.json: ${String(rel)}`);
  }
}

export function verifyLocalChecksums({
  manifestPath = DEFAULT_MANIFEST_PATH,
  skillRoot = DEFAULT_SKILL_ROOT,
  write = false,
} = {}) {
  const manifest = readJson(manifestPath);
  if (!manifest || manifest.schemaVersion !== 1 || !Array.isArray(manifest.kernels)) {
    throw new Error(`invalid kernel-checksums.json schema at ${manifestPath}`);
  }
  const errors = [];
  let checkedFiles = 0;
  let updated = false;

  for (const kernel of manifest.kernels) {
    const slug = String(kernel.localSlug || kernel.canonicalSlug || "").trim();
    if (!slug || !kernel.files || typeof kernel.files !== "object") {
      errors.push(`invalid kernel entry: ${JSON.stringify(kernel)}`);
      continue;
    }
    for (const [logicalKey, meta] of Object.entries(kernel.files)) {
      try {
        assertSafeRelativePath(meta?.localPath);
      } catch (err) {
        errors.push(`${slug}:${logicalKey}: ${err.message}`);
        continue;
      }
      const absPath = path.resolve(skillRoot, slug, meta.localPath);
      if (!fs.existsSync(absPath)) {
        errors.push(`${slug}:${logicalKey}: missing file ${meta.localPath}`);
        continue;
      }
      const digest = sha256Normalized(absPath);
      checkedFiles += 1;
      if (write) {
        if (meta.sha256 !== digest) {
          meta.sha256 = digest;
          updated = true;
        }
      } else if (meta.sha256 !== digest) {
        errors.push(
          `${slug}:${logicalKey}: sha256 mismatch (recorded=${meta.sha256 || "(empty)"}, actual=${digest})`
        );
      }
    }
  }

  if (write && errors.length === 0) {
    fs.writeFileSync(manifestPath, `${JSON.stringify(manifest, null, 2)}\n`, "utf8");
  }
  return { ok: errors.length === 0, checkedFiles, updated, errors, manifest };
}

export function verifyAgainstPeer({
  localManifestPath = DEFAULT_MANIFEST_PATH,
  localSkillRoot = DEFAULT_SKILL_ROOT,
  peerRepoRoot,
} = {}) {
  const local = verifyLocalChecksums({ manifestPath: localManifestPath, skillRoot: localSkillRoot });
  const peerManifestPath = path.join(peerRepoRoot, PEER_MANIFEST_REL);
  const peerSkillRoot = path.join(peerRepoRoot, PEER_SKILLS_REL);
  if (!fs.existsSync(peerManifestPath)) {
    return {
      ok: false,
      checkedKernels: 0,
      errors: [...local.errors, `peer manifest not found: ${peerManifestPath}`],
    };
  }
  const peerManifest = readJson(peerManifestPath);
  const peerByCanonical = new Map(
    (Array.isArray(peerManifest.kernels) ? peerManifest.kernels : []).map((k) => [k.canonicalSlug, k])
  );
  const errors = [...local.errors];
  let checkedKernels = 0;

  for (const kernel of local.manifest.kernels) {
    const peer = peerByCanonical.get(kernel.canonicalSlug);
    if (!peer) {
      errors.push(`peer missing canonical kernel "${kernel.canonicalSlug}"`);
      continue;
    }
    checkedKernels += 1;
    const localKeys = Object.keys(kernel.files || {}).sort();
    const peerKeys = Object.keys(peer.files || {}).sort();
    if (JSON.stringify(localKeys) !== JSON.stringify(peerKeys)) {
      errors.push(
        `${kernel.canonicalSlug}: file key set mismatch (local=${localKeys.join(",")}, peer=${peerKeys.join(",")})`
      );
      continue;
    }
    for (const logicalKey of localKeys) {
      const localAbs = path.resolve(localSkillRoot, kernel.localSlug, kernel.files[logicalKey].localPath);
      const peerAbs = path.resolve(peerSkillRoot, peer.localSlug, peer.files[logicalKey].localPath);
      if (!fs.existsSync(localAbs)) {
        errors.push(`${kernel.canonicalSlug}:${logicalKey}: missing local file`);
        continue;
      }
      if (!fs.existsSync(peerAbs)) {
        errors.push(`${kernel.canonicalSlug}:${logicalKey}: missing peer file`);
        continue;
      }
      const localDigest = sha256Normalized(localAbs);
      const peerDigest = sha256Normalized(peerAbs);
      if (localDigest !== peerDigest) {
        errors.push(
          `${kernel.canonicalSlug}:${logicalKey}: cross-repo sha256 drift (gateway=${localDigest}, client=${peerDigest})`
        );
      }
    }
  }
  return { ok: errors.length === 0, checkedKernels, errors };
}

function main() {
  const args = process.argv.slice(2);
  const write = args.includes("--write");
  const againstIdx = args.indexOf("--against");
  if (write && againstIdx !== -1) {
    console.error("cannot combine --write with --against");
    process.exit(2);
  }
  if (againstIdx !== -1) {
    const peerRoot = args[againstIdx + 1];
    if (!peerRoot) {
      console.error("--against requires a sibling omnimux-client repo root path");
      process.exit(2);
    }
    const res = verifyAgainstPeer({ peerRepoRoot: path.resolve(peerRoot) });
    if (!res.ok) {
      console.error(`verify-skill-kernel-sync --against failed:\n- ${res.errors.join("\n- ")}`);
      process.exit(1);
    }
    console.log(`verify-skill-kernel-sync --against: OK (${res.checkedKernels} shared kernel(s) aligned)`);
    return;
  }
  const res = verifyLocalChecksums({ write });
  if (!res.ok) {
    console.error(`verify-skill-kernel-sync failed:\n- ${res.errors.join("\n- ")}`);
    process.exit(1);
  }
  console.log(
    write
      ? `verify-skill-kernel-sync --write: OK (${res.checkedFiles} file(s), updated=${res.updated})`
      : `verify-skill-kernel-sync: OK (${res.checkedFiles} file(s) verified)`
  );
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  main();
}
