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
export const ALLOWED_PEER_LOCAL_ROOTS = new Set(["catalog/skills", "skills"]);
const PEER_MARKET_REL = path.join("plugins", "plugins", "omnimux-market");
const PEER_MANIFEST_REL = path.join(PEER_MARKET_REL, "catalog", "kernel-checksums.json");

export function sha256Normalized(filePath) {
  const raw = fs.readFileSync(filePath, "utf8").replace(/\r\n/g, "\n");
  return crypto.createHash("sha256").update(raw, "utf8").digest("hex");
}

function readJson(filePath) {
  return JSON.parse(fs.readFileSync(filePath, "utf8"));
}

function assertSafeSlug(slug) {
  if (
    typeof slug !== "string" ||
    !slug.trim() ||
    slug !== slug.trim() ||
    slug === "." ||
    slug === ".." ||
    slug.includes("/") ||
    slug.includes("\\") ||
    /^[a-zA-Z]:/.test(slug) ||
    path.isAbsolute(slug)
  ) {
    throw new Error(`unsafe skill slug in kernel-checksums.json: ${String(slug)}`);
  }
}

function assertSafeRelativePath(rel) {
  if (
    typeof rel !== "string" ||
    !rel.trim() ||
    /^[a-zA-Z]:/.test(rel) ||
    path.isAbsolute(rel) ||
    rel.split(/[\\/]/).includes("..")
  ) {
    throw new Error(`unsafe relative path in kernel-checksums.json: ${String(rel)}`);
  }
}

function resolvePeerSkillRoot(peerRepoRoot, peerKernel) {
  const raw = peerKernel?.localRoot;
  const rootKey = raw === undefined || raw === null || raw === "" ? "catalog/skills" : raw;
  if (typeof rootKey !== "string" || !ALLOWED_PEER_LOCAL_ROOTS.has(rootKey.trim())) {
    throw new Error(`disallowed peer localRoot in kernel-checksums.json: ${String(raw)}`);
  }
  return path.join(peerRepoRoot, PEER_MARKET_REL, rootKey.trim());
}

function resolveSafeKernelFile(skillRoot, slug, relPath) {
  assertSafeSlug(slug);
  assertSafeRelativePath(relPath);
  const rootAbs = path.resolve(skillRoot);
  const absPath = path.resolve(rootAbs, slug, relPath);
  const rel = path.relative(rootAbs, absPath);
  if (!rel || rel === ".." || rel.startsWith(`..${path.sep}`) || path.isAbsolute(rel)) {
    throw new Error(`unsafe resolved path outside skill root: ${slug}/${relPath}`);
  }
  return absPath;
}

function indexKernelsByCanonical(kernels, label, errors) {
  const byCanonical = new Map();
  for (const kernel of kernels) {
    const canonical = typeof kernel?.canonicalSlug === "string" ? kernel.canonicalSlug.trim() : "";
    if (!canonical) {
      errors.push(`${label}: invalid kernel entry missing canonicalSlug`);
      continue;
    }
    if (byCanonical.has(canonical)) {
      errors.push(`${label}: duplicate canonicalSlug "${canonical}"`);
      continue;
    }
    byCanonical.set(canonical, kernel);
  }
  return byCanonical;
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
  const seenCanonical = new Set();
  const failedKernels = new Set();
  let checkedFiles = 0;
  let updated = false;

  for (const kernel of manifest.kernels) {
    const canonical = typeof kernel?.canonicalSlug === "string" ? kernel.canonicalSlug.trim() : "";
    const slug = String(kernel?.localSlug || kernel?.canonicalSlug || "").trim();
    if (!canonical || !slug || !kernel.files || typeof kernel.files !== "object" || Array.isArray(kernel.files)) {
      errors.push(`invalid kernel entry: ${JSON.stringify(kernel)}`);
      if (canonical) failedKernels.add(canonical);
      continue;
    }
    if (seenCanonical.has(canonical)) {
      errors.push(`duplicate canonicalSlug "${canonical}"`);
      failedKernels.add(canonical);
      continue;
    }
    seenCanonical.add(canonical);
    try {
      assertSafeSlug(slug);
    } catch (err) {
      errors.push(`${slug}: ${err.message}`);
      failedKernels.add(canonical);
      continue;
    }
    for (const [logicalKey, meta] of Object.entries(kernel.files)) {
      let absPath;
      try {
        absPath = resolveSafeKernelFile(skillRoot, slug, meta?.localPath);
      } catch (err) {
        errors.push(`${slug}:${logicalKey}: ${err.message}`);
        failedKernels.add(canonical);
        continue;
      }
      if (!fs.existsSync(absPath)) {
        errors.push(`${slug}:${logicalKey}: missing file ${meta.localPath}`);
        failedKernels.add(canonical);
        continue;
      }
      const stat = fs.lstatSync(absPath);
      if (!stat.isFile()) {
        errors.push(`${slug}:${logicalKey}: expected regular file at ${meta.localPath}`);
        failedKernels.add(canonical);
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

  if (write && errors.length === 0 && updated) {
    fs.writeFileSync(manifestPath, `${JSON.stringify(manifest, null, 2)}\n`, "utf8");
  }
  return { ok: errors.length === 0, checkedFiles, updated, errors, failedKernels, manifest };
}

export function verifyAgainstPeer({
  localManifestPath = DEFAULT_MANIFEST_PATH,
  localSkillRoot = DEFAULT_SKILL_ROOT,
  peerRepoRoot,
} = {}) {
  const local = verifyLocalChecksums({ manifestPath: localManifestPath, skillRoot: localSkillRoot });
  const peerManifestPath = path.join(peerRepoRoot, PEER_MANIFEST_REL);
  if (!fs.existsSync(peerManifestPath)) {
    return {
      ok: false,
      checkedKernels: 0,
      errors: [...local.errors, `peer manifest not found: ${peerManifestPath}`],
    };
  }
  const peerManifest = readJson(peerManifestPath);
  if (!peerManifest || peerManifest.schemaVersion !== 1 || !Array.isArray(peerManifest.kernels)) {
    return {
      ok: false,
      checkedKernels: 0,
      errors: [...local.errors, `invalid peer kernel-checksums.json schema at ${peerManifestPath}`],
    };
  }
  const errors = [...local.errors];
  const peerByCanonical = indexKernelsByCanonical(peerManifest.kernels, "peer", errors);
  let checkedKernels = 0;
  const comparedCanonical = new Set();

  for (const kernel of local.manifest.kernels) {
    const canonical = typeof kernel?.canonicalSlug === "string" ? kernel.canonicalSlug.trim() : "";
    if (!canonical || comparedCanonical.has(canonical) || local.failedKernels.has(canonical)) {
      continue;
    }
    comparedCanonical.add(canonical);
    const peer = peerByCanonical.get(canonical);
    if (!peer) {
      errors.push(`peer missing canonical kernel "${canonical}"`);
      continue;
    }
    if (!peer.files || typeof peer.files !== "object" || Array.isArray(peer.files)) {
      errors.push(`peer kernel "${canonical}": invalid files map`);
      continue;
    }
    const localSlug = String(kernel.localSlug || kernel.canonicalSlug || "").trim();
    const peerSlug = String(peer.localSlug || peer.canonicalSlug || "").trim();
    let peerSkillRoot;
    try {
      assertSafeSlug(peerSlug);
      peerSkillRoot = resolvePeerSkillRoot(peerRepoRoot, peer);
    } catch (err) {
      errors.push(`peer:${canonical}: ${err.message}`);
      continue;
    }
    checkedKernels += 1;
    const localKeys = Object.keys(kernel.files || {}).sort();
    const peerKeys = Object.keys(peer.files || {}).sort();
    if (JSON.stringify(localKeys) !== JSON.stringify(peerKeys)) {
      errors.push(
        `${canonical}: file key set mismatch (local=${localKeys.join(",")}, peer=${peerKeys.join(",")})`
      );
      continue;
    }
    for (const logicalKey of localKeys) {
      let localAbs;
      let peerAbs;
      try {
        localAbs = resolveSafeKernelFile(localSkillRoot, localSlug, kernel.files[logicalKey]?.localPath);
        peerAbs = resolveSafeKernelFile(peerSkillRoot, peerSlug, peer.files[logicalKey]?.localPath);
      } catch (err) {
        errors.push(`${canonical}:${logicalKey}: ${err.message}`);
        continue;
      }
      if (!fs.existsSync(localAbs)) {
        errors.push(`${canonical}:${logicalKey}: missing local file`);
        continue;
      }
      if (!fs.existsSync(peerAbs)) {
        errors.push(`${canonical}:${logicalKey}: missing peer file`);
        continue;
      }
      if (!fs.lstatSync(localAbs).isFile()) {
        errors.push(`${canonical}:${logicalKey}: local path is not a regular file`);
        continue;
      }
      if (!fs.lstatSync(peerAbs).isFile()) {
        errors.push(`${canonical}:${logicalKey}: peer path is not a regular file`);
        continue;
      }
      const localDigest = sha256Normalized(localAbs);
      const peerDigest = sha256Normalized(peerAbs);
      if (localDigest !== peerDigest) {
        errors.push(
          `${canonical}:${logicalKey}: cross-repo sha256 drift (gateway=${localDigest}, client=${peerDigest})`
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
