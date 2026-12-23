"use strict";

const { test, afterEach } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { pathToFileURL } = require("node:url");

const tempDirs = [];
afterEach(() => {
  for (const dir of tempDirs.splice(0)) fs.rmSync(dir, { recursive: true, force: true });
});

async function loadVerifier() {
  return import(pathToFileURL(path.join(__dirname, "..", "scripts", "verify-skill-kernel-sync.mjs")).href);
}

test("verify-skill-kernel-sync: rejects unsafe slugs, traversal, Windows drive paths, duplicate slugs, invalid peer schema, and disallowed peer localRoot", async () => {
  const { verifyLocalChecksums, verifyAgainstPeer } = await loadVerifier();
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "omx-gw-kernel-sec-"));
  tempDirs.push(root);
  const localSkills = path.join(root, "gw-skills");
  const peerRepo = path.join(root, "client");
  const peerCatalog = path.join(peerRepo, "plugins", "plugins", "omnimux-market", "catalog", "skills");
  const peerInternal = path.join(peerRepo, "plugins", "plugins", "omnimux-market", "skills");
  fs.mkdirSync(path.join(localSkills, "demo-gw", "references"), { recursive: true });
  fs.mkdirSync(path.join(peerCatalog, "dot-client", "references"), { recursive: true });
  fs.mkdirSync(path.join(peerInternal, "internal-client", "references"), { recursive: true });

  fs.writeFileSync(path.join(localSkills, "demo-gw", "references", "..notes.md"), "hello\n");
  fs.writeFileSync(path.join(peerCatalog, "dot-client", "references", "..notes.md"), "hello\n");
  fs.writeFileSync(path.join(peerInternal, "internal-client", "references", "core.md"), "core\n");

  const localManifest = path.join(root, "gw-kernel-checksums.json");
  const peerManifest = path.join(peerRepo, "plugins", "plugins", "omnimux-market", "catalog", "kernel-checksums.json");

  const validLocal = {
    canonicalSlug: "demo-gw",
    localSlug: "demo-gw",
    ssotRepo: "omnimux-client",
    files: { "references/..notes.md": { localPath: "references/..notes.md", sha256: "" } },
  };

  for (const badSlug of ["../../etc", "nested/slug"]) {
    fs.writeFileSync(localManifest, JSON.stringify({ schemaVersion: 1, kernels: [{ ...validLocal, localSlug: badSlug }] }));
    const res = verifyLocalChecksums({ manifestPath: localManifest, skillRoot: localSkills });
    assert.equal(res.ok, false);
    assert.match(res.errors.join("\n"), /unsafe skill slug/);
  }

  fs.writeFileSync(localManifest, JSON.stringify({
    schemaVersion: 1,
    kernels: [{ ...validLocal, files: { escape: { localPath: "C:/Windows/win.ini", sha256: "" } } }],
  }));
  assert.match(verifyLocalChecksums({ manifestPath: localManifest, skillRoot: localSkills }).errors.join("\n"), /unsafe relative path/);

  fs.writeFileSync(localManifest, JSON.stringify({ schemaVersion: 1, kernels: [validLocal, { ...validLocal, localSlug: "other" }] }));
  assert.match(verifyLocalChecksums({ manifestPath: localManifest, skillRoot: localSkills }).errors.join("\n"), /duplicate canonicalSlug/);

  // Write valid local manifest (also validates ..notes.md is allowed)
  fs.writeFileSync(localManifest, JSON.stringify({ schemaVersion: 1, kernels: [validLocal] }));
  const wrote = verifyLocalChecksums({ manifestPath: localManifest, skillRoot: localSkills, write: true });
  assert.equal(wrote.ok, true, wrote.errors.join("\n"));

  // Peer invalid schema
  fs.writeFileSync(peerManifest, JSON.stringify({ schemaVersion: 9, kernels: {} }));
  assert.match(verifyAgainstPeer({ localManifestPath: localManifest, localSkillRoot: localSkills, peerRepoRoot: peerRepo }).errors.join("\n"), /invalid peer kernel-checksums\.json schema/);

  // Peer duplicate canonicalSlug
  const validPeer = {
    canonicalSlug: "demo-gw",
    localSlug: "dot-client",
    ssotRepo: "omnimux-client",
    files: { "references/..notes.md": { localPath: "references/..notes.md", sha256: "" } },
  };
  fs.writeFileSync(peerManifest, JSON.stringify({ schemaVersion: 1, kernels: [validPeer, validPeer] }));
  assert.match(verifyAgainstPeer({ localManifestPath: localManifest, localSkillRoot: localSkills, peerRepoRoot: peerRepo }).errors.join("\n"), /peer: duplicate canonicalSlug/);

  // Peer traversal path
  fs.writeFileSync(peerManifest, JSON.stringify({
    schemaVersion: 1,
    kernels: [{ ...validPeer, files: { "references/..notes.md": { localPath: "../../../etc/passwd", sha256: "" } } }],
  }));
  assert.match(verifyAgainstPeer({ localManifestPath: localManifest, localSkillRoot: localSkills, peerRepoRoot: peerRepo }).errors.join("\n"), /unsafe relative path/);

  // Peer disallowed localRoot
  fs.writeFileSync(peerManifest, JSON.stringify({
    schemaVersion: 1,
    kernels: [{ ...validPeer, localRoot: "../outside" }],
  }));
  assert.match(verifyAgainstPeer({ localManifestPath: localManifest, localSkillRoot: localSkills, peerRepoRoot: peerRepo }).errors.join("\n"), /disallowed peer localRoot/);

  // Peer allowed localRoot: "skills" succeeds
  fs.writeFileSync(path.join(localSkills, "demo-gw", "references", "core.md"), "core\n");
  fs.writeFileSync(localManifest, JSON.stringify({
    schemaVersion: 1,
    kernels: [{
      canonicalSlug: "internal-gw",
      localSlug: "demo-gw",
      ssotRepo: "omnimux-client",
      files: { "references/core.md": { localPath: "references/core.md", sha256: "" } },
    }],
  }));
  assert.equal(verifyLocalChecksums({ manifestPath: localManifest, skillRoot: localSkills, write: true }).ok, true);
  fs.writeFileSync(peerManifest, JSON.stringify({
    schemaVersion: 1,
    kernels: [{
      canonicalSlug: "internal-gw",
      localRoot: "skills",
      localSlug: "internal-client",
      ssotRepo: "omnimux-client",
      files: { "references/core.md": { localPath: "references/core.md", sha256: "" } },
    }],
  }));
  const aligned = verifyAgainstPeer({ localManifestPath: localManifest, localSkillRoot: localSkills, peerRepoRoot: peerRepo });
  assert.equal(aligned.ok, true, aligned.errors.join("\n"));
});
