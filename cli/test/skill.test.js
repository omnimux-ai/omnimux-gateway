"use strict";

const { test, beforeEach, afterEach } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("fs");
const os = require("os");
const path = require("path");

const skill = require("../src/lib/skill");
const { openUrl, validateOpenUrl } = require("../src/lib/open-url");

let dir;
let home;
let savedEnv;

function writeMiniTree(root) {
  fs.mkdirSync(path.join(root, "omnimux"), { recursive: true });
  fs.mkdirSync(path.join(root, "recreate-viral-video"), { recursive: true });
  fs.writeFileSync(
    path.join(root, "manifest.json"),
    JSON.stringify({
      version: 1,
      skills: [
        { id: "omnimux", path: "omnimux", role: "shared", required: true },
        {
          id: "recreate-viral-video",
          path: "recreate-viral-video",
          role: "business",
          requires: ["omnimux"],
        },
      ],
    })
  );
  fs.writeFileSync(path.join(root, "omnimux", "SKILL.md"), "---\nname: omnimux\n---\n# hub\n");
  fs.writeFileSync(
    path.join(root, "recreate-viral-video", "SKILL.md"),
    "---\nname: recreate-viral-video\n---\n# viral\n"
  );
}

beforeEach(() => {
  savedEnv = {
    OMNIMUX_CONFIG_DIR: process.env.OMNIMUX_CONFIG_DIR,
    OMNIMUX_SKILL_SOURCE: process.env.OMNIMUX_SKILL_SOURCE,
    OMNIMUX_HOME: process.env.OMNIMUX_HOME,
    HOME: process.env.HOME,
  };
  dir = fs.mkdtempSync(path.join(os.tmpdir(), "omnimux-skill-"));
  home = path.join(dir, "home");
  fs.mkdirSync(home, { recursive: true });
  process.env.OMNIMUX_CONFIG_DIR = path.join(dir, "cfg");
  process.env.OMNIMUX_HOME = home;
  process.env.HOME = home;
  const src = path.join(dir, "pkg-skill");
  writeMiniTree(src);
  process.env.OMNIMUX_SKILL_SOURCE = src;
});

afterEach(() => {
  for (const [k, v] of Object.entries(savedEnv)) {
    if (v === undefined) delete process.env[k];
    else process.env[k] = v;
  }
  fs.rmSync(dir, { recursive: true, force: true });
});

test("install --user creates flat sibling skill dirs", () => {
  const result = skill.installSkill({ scope: "user", mode: "link" });
  assert.equal(result.success, true);
  assert.equal(result.installed.length, 2);
  const hub = skill.defaultTargetPath("user", "omnimux");
  const viral = skill.defaultTargetPath("user", "recreate-viral-video");
  assert.ok(fs.lstatSync(hub).isSymbolicLink());
  assert.ok(fs.lstatSync(viral).isSymbolicLink());
  assert.ok(fs.existsSync(path.join(hub, "SKILL.md")));
  assert.ok(fs.existsSync(path.join(viral, "SKILL.md")));
  const reg = skill.loadSkillTargets();
  assert.equal(reg.schema, 2);
  assert.equal(reg.targets.length, 2);
});

test("install --project copy writes per-skill meta", () => {
  const project = path.join(dir, "proj");
  fs.mkdirSync(project, { recursive: true });
  const result = skill.installSkill({
    scope: "project",
    mode: "copy",
    cwd: project,
    cliVersion: "0.2.7",
  });
  assert.equal(result.success, true);
  const viral = skill.defaultTargetPath("project", "recreate-viral-video", project);
  const meta = JSON.parse(fs.readFileSync(path.join(viral, skill.META_FILENAME), "utf8"));
  assert.equal(meta.cli_version, "0.2.7");
  assert.equal(meta.skill_id, "recreate-viral-video");
});

test("legacy whole-tree omnimux install is migrated on reinstall", () => {
  const project = path.join(dir, "legacy-proj");
  const skillsRoot = path.join(project, ".agents", "skills");
  fs.mkdirSync(skillsRoot, { recursive: true });
  // Simulate 0.2.6: single link to package skill root (contains multiple skills)
  const bundle = path.join(skillsRoot, "omnimux");
  fs.symlinkSync(process.env.OMNIMUX_SKILL_SOURCE, bundle, "dir");
  assert.equal(skill.isLegacyBundleInstall(bundle), true);

  const result = skill.installSkill({ scope: "project", mode: "link", cwd: project });
  assert.equal(result.success, true);
  assert.equal(result.legacy_bundle_migrated, true);
  assert.ok(fs.existsSync(skill.defaultTargetPath("project", "omnimux", project)));
  assert.ok(fs.existsSync(skill.defaultTargetPath("project", "recreate-viral-video", project)));
  // Flat hub must NOT be a bundle (no nested peer skill ids inside)
  const hubResolved = fs.realpathSync(skill.defaultTargetPath("project", "omnimux", project));
  assert.ok(fs.existsSync(path.join(hubResolved, "SKILL.md")));
  assert.equal(fs.existsSync(path.join(hubResolved, "recreate-viral-video")), false);
});

test("status reports catalog and agent_skills", () => {
  skill.installSkill({ scope: "user", mode: "link" });
  const st = skill.skillStatus();
  assert.equal(st.success, true);
  assert.ok(st.catalog.some((c) => c.id === "recreate-viral-video"));
  assert.ok(st.agent_skills.some((a) => a.skill_id === "recreate-viral-video"));
});

test("uninstall removes flat skills for scope", () => {
  skill.installSkill({ scope: "user", mode: "link" });
  const u = skill.uninstallSkill("user");
  assert.equal(u.success, true);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "omnimux")), false);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "recreate-viral-video")), false);
  assert.equal(skill.loadSkillTargets().targets.length, 0);
});

test("uninstall rejects path traversal skill ids without touching sibling directories", () => {
  const sentinel = path.join(home, ".agents", "sentinel-keep");
  fs.mkdirSync(sentinel, { recursive: true });
  fs.writeFileSync(path.join(sentinel, "keep.txt"), "ok");

  for (const badId of ["../sentinel-keep", "../../tmp", "foo/bar", "..", "a\\b"]) {
    const res = skill.uninstallSkill("user", { skillId: badId });
    assert.equal(res.success, false, `expected rejection for ${badId}`);
    assert.throws(() => skill.defaultTargetPath("user", badId));
  }
  assert.equal(fs.existsSync(path.join(sentinel, "keep.txt")), true);
});

test("openUrl rejects non-http protocols, control chars, and shell injection payloads", () => {
  assert.equal(validateOpenUrl("https://omnimux.ai/oauth?ticket=abc").ok, true);
  assert.equal(validateOpenUrl("http://127.0.0.1:3000/login").ok, true);

  for (const bad of [
    "javascript:alert(1)",
    "file:///etc/passwd",
    "ms-msdt:/id",
    "https://omnimux.ai/a\ncalc.exe",
    "https://omnimux.ai/a\rcalc.exe",
    "-a Calculator",
    "",
  ]) {
    assert.equal(validateOpenUrl(bad).ok, false, `expected reject for ${JSON.stringify(bad)}`);
    assert.equal(openUrl(bad).ok, false, `openUrl must reject ${JSON.stringify(bad)}`);
  }
});

function writeTieredTree(root) {
  fs.mkdirSync(path.join(root, "omnimux"), { recursive: true });
  fs.mkdirSync(path.join(root, "omnimux-research"), { recursive: true });
  fs.mkdirSync(path.join(root, "a-plus-content"), { recursive: true });
  fs.mkdirSync(path.join(root, "infographic"), { recursive: true });
  fs.writeFileSync(
    path.join(root, "manifest.json"),
    JSON.stringify({
      version: 1,
      skills: [
        { id: "omnimux", path: "omnimux", role: "shared", tier: "core", required: true },
        { id: "omnimux-research", path: "omnimux-research", role: "business", tier: "core", requires: ["omnimux"] },
        { id: "a-plus-content", path: "a-plus-content", role: "business", tier: "library", requires: ["omnimux"] },
        { id: "infographic", path: "infographic", role: "business", tier: "library", requires: ["omnimux"] },
      ],
    })
  );
  fs.writeFileSync(path.join(root, "omnimux", "SKILL.md"), "---\nname: omnimux\n---\n# hub\n");
  fs.writeFileSync(path.join(root, "omnimux-research", "SKILL.md"), "---\nname: omnimux-research\n---\n# research\n");
  fs.writeFileSync(path.join(root, "a-plus-content", "SKILL.md"), "---\nname: a-plus-content\n---\n# aplus\n");
  fs.writeFileSync(path.join(root, "infographic", "SKILL.md"), "---\nname: infographic\n---\n# infographic\n");
}

test("install respects --profile core vs all vs --only", () => {
  const tieredSrc = path.join(dir, "tiered-skill");
  writeTieredTree(tieredSrc);
  process.env.OMNIMUX_SKILL_SOURCE = tieredSrc;

  const coreRes = skill.installSkill({ scope: "user", mode: "link" });
  assert.equal(coreRes.success, true);
  assert.equal(coreRes.profile, "core");
  assert.deepEqual(
    coreRes.installed.map((x) => x.skill_id),
    ["omnimux", "omnimux-research"]
  );
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "a-plus-content")), false);

  const allRes = skill.installSkill({ scope: "user", profile: "all", mode: "link" });
  assert.equal(allRes.success, true);
  assert.equal(allRes.profile, "all");
  assert.equal(allRes.installed.length, 4);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "a-plus-content")), true);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "infographic")), true);

  skill.uninstallSkill("user");
  const onlyLib = skill.installSkill({ scope: "user", skillIds: ["a-plus-content"], mode: "copy" });
  assert.equal(onlyLib.success, true);
  assert.deepEqual(
    onlyLib.installed.map((x) => x.skill_id),
    ["a-plus-content"]
  );
  // Syncing a root with one --only library skill must not escalate to all library skills
  const syncedSubset = skill.syncAllSkills({ scopes: ["user"], includeDiscovered: false });
  assert.equal(syncedSubset.success, true);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "infographic")), false);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "omnimux")), false);

  // Core + extra --only library skill preserves both without pulling unrelated library skills
  skill.installSkill({ scope: "user", profile: "core", mode: "copy" });
  skill.installSkill({ scope: "user", skillIds: ["a-plus-content"], mode: "copy" });
  const syncedCorePlus = skill.syncAllSkills({ scopes: ["user"], includeDiscovered: false });
  assert.equal(syncedCorePlus.success, true);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "omnimux")), true);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "omnimux-research")), true);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "a-plus-content")), true);
  assert.equal(fs.existsSync(skill.defaultTargetPath("user", "infographic")), false);
});

test("install supports --target claude/codex/auto/all and custom --dir with sync and status", () => {
  const tieredSrc = path.join(dir, "host-skill");
  writeTieredTree(tieredSrc);
  process.env.OMNIMUX_SKILL_SOURCE = tieredSrc;

  // Create .claude and .codex markers so --target auto detects them
  fs.mkdirSync(path.join(home, ".claude"), { recursive: true });
  fs.mkdirSync(path.join(home, ".codex"), { recursive: true });

  const autoRes = skill.installSkill({ scope: "user", target: "auto", mode: "link" });
  assert.equal(autoRes.success, true);
  assert.equal(fs.existsSync(path.join(home, ".agents", "skills", "omnimux", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "omnimux", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".codex", "skills", "omnimux", "SKILL.md")), true);

  const allTargetsRes = skill.installSkill({ scope: "user", target: "all", mode: "link" });
  assert.equal(allTargetsRes.success, true);
  assert.equal(fs.existsSync(path.join(home, ".workbuddy-ai", "skills", "omnimux", "SKILL.md")), true);

  const customDir = path.join(dir, "custom-host", "skills");
  const customRes = skill.installSkill({ dir: customDir, profile: "all", mode: "copy", cliVersion: "0.0.1" });
  assert.equal(customRes.success, true);
  assert.equal(customRes.scope, "custom");
  assert.equal(fs.existsSync(path.join(customDir, "a-plus-content", "SKILL.md")), true);

  const st = skill.skillStatus();
  assert.equal(st.success, true);
  assert.ok(st.agent_skills.some((a) => a.target === "claude" && a.skill_id === "omnimux"));
  assert.ok(st.agent_skills.some((a) => a.scope === "custom" && a.skill_id === "a-plus-content"));
  assert.ok(st.drifts.some((d) => d.reason === "copy_version_behind" && d.path.startsWith(customDir)));

  const synced = skill.syncAllSkills({ includeDiscovered: true });
  assert.equal(synced.success, true);
  const customMeta = JSON.parse(fs.readFileSync(path.join(customDir, "a-plus-content", skill.META_FILENAME), "utf8"));
  assert.equal(customMeta.cli_version, require("../package.json").version);

  const unCustom = skill.uninstallSkill("custom", { dir: customDir });
  assert.equal(unCustom.success, true);
  assert.equal(fs.existsSync(path.join(customDir, "omnimux")), false);
});

test("CLI skill command supports --dir and validates --profile/--target", () => {
  const { spawnSync } = require("node:child_process");
  const BIN = path.join(__dirname, "..", "src", "bin.js");
  const customDir = path.join(dir, "spawn-custom-skills");
  const env = {
    ...process.env,
    OMNIMUX_CONFIG_DIR: process.env.OMNIMUX_CONFIG_DIR,
    OMNIMUX_SKILL_SOURCE: process.env.OMNIMUX_SKILL_SOURCE,
    OMNIMUX_HOME: home,
    HOME: home,
    OMNIMUX_AUTO_UPDATE: "0",
    OMNIMUX_NO_UPDATE_NOTIFIER: "1",
    OMNIMUX_NO_SKILLS_NOTIFIER: "1",
  };
  const okRes = spawnSync(process.execPath, [BIN, "skill", "install", "--dir", customDir], {
    encoding: "utf8",
    env,
  });
  assert.equal(okRes.status, 0, okRes.stderr);
  const okEnv = JSON.parse(okRes.stdout);
  assert.equal(okEnv.meta.command, "skill.install");
  assert.equal(okEnv.data.scope, "custom");
  assert.equal(fs.existsSync(path.join(customDir, "omnimux", "SKILL.md")), true);

  const badProf = spawnSync(process.execPath, [BIN, "skill", "install", "--user", "--profile", "bogus"], {
    encoding: "utf8",
    env,
  });
  assert.equal(badProf.status, 3);
  assert.equal(JSON.parse(badProf.stderr).error.type, "usage");

  const badTarget = spawnSync(process.execPath, [BIN, "skill", "install", "--user", "--target", "bogus"], {
    encoding: "utf8",
    env,
  });
  assert.equal(badTarget.status, 3);
  assert.equal(JSON.parse(badTarget.stderr).error.type, "usage");
});

test("CLI skill update syncs user hosts and uninstall handles multi-ID --only and invalid flag combinations", () => {
  const { spawnSync } = require("node:child_process");
  const BIN = path.join(__dirname, "..", "src", "bin.js");
  const tieredSrc = path.join(dir, "cli-tiered-skill");
  writeTieredTree(tieredSrc);
  const customDir = path.join(dir, "cli-custom-conflict");
  const env = {
    ...process.env,
    OMNIMUX_CONFIG_DIR: process.env.OMNIMUX_CONFIG_DIR,
    OMNIMUX_SKILL_SOURCE: tieredSrc,
    OMNIMUX_HOME: home,
    HOME: home,
    OMNIMUX_AUTO_UPDATE: "0",
    OMNIMUX_NO_UPDATE_NOTIFIER: "1",
    OMNIMUX_NO_SKILLS_NOTIFIER: "1",
  };
  const run = (args) => spawnSync(process.execPath, [BIN, ...args], { encoding: "utf8", env });

  assert.equal(run(["skill", "install", "--user", "--target", "claude", "--profile", "all", "--mode", "copy"]).status, 0);
  assert.equal(run(["skill", "install", "--user", "--target", "workbuddy", "--mode", "copy"]).status, 0);

  const up = run(["skill", "update", "--user"]);
  assert.equal(up.status, 0, up.stderr);
  const upEnv = JSON.parse(up.stdout);
  assert.equal(upEnv.data.results.length, 2);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "a-plus-content", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "infographic", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".workbuddy-ai", "skills", "omnimux", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".workbuddy-ai", "skills", "a-plus-content", "SKILL.md")), false);

  // Conflicting scope flags fail closed with exit 3
  assert.equal(run(["skill", "install", "--user", "--project"]).status, 3);
  assert.equal(run(["skill", "install", "--dir", customDir, "--user"]).status, 3);
  assert.equal(run(["skill", "install", "--project", "--target", "claude"]).status, 3);

  // Empty --only fails closed with exit 3 without deleting installed skills
  assert.equal(run(["skill", "uninstall", "--user", "--only="]).status, 3);
  assert.equal(run(["skill", "uninstall", "--user", "--only", ""]).status, 3);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "omnimux", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".workbuddy-ai", "skills", "omnimux", "SKILL.md")), true);

  // Multi-ID uninstall removes only the requested IDs in target host
  const multiUn = run(["skill", "uninstall", "--user", "--target", "claude", "--only", "omnimux-research,a-plus-content"]);
  assert.equal(multiUn.status, 0, multiUn.stderr);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "omnimux-research")), false);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "a-plus-content")), false);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "omnimux", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".claude", "skills", "infographic", "SKILL.md")), true);
  assert.equal(fs.existsSync(path.join(home, ".workbuddy-ai", "skills", "omnimux-research", "SKILL.md")), true);

  // Unknown or partial-unknown --only exits 3 (usage), never exit 1 (api/upstream)
  const unkOnly = run(["skill", "install", "--user", "--only", "does-not-exist"]);
  assert.equal(unkOnly.status, 3, unkOnly.stderr);
  assert.equal(JSON.parse(unkOnly.stderr).error.type, "usage");

  const partialUnk = run(["skill", "install", "--user", "--only", "omnimux,typo"]);
  assert.equal(partialUnk.status, 3, partialUnk.stderr);
  assert.equal(JSON.parse(partialUnk.stderr).error.type, "usage");

  const upUnk = run(["skill", "update", "--user", "--only", "does-not-exist"]);
  assert.equal(upUnk.status, 3, upUnk.stderr);
  assert.equal(JSON.parse(upUnk.stderr).error.type, "usage");

  // Invalid or trailing --mode exits 3 (usage)
  for (const modeArgs of [
    ["skill", "install", "--user", "--mode", "bogus"],
    ["skill", "install", "--user", "--mode="],
    ["skill", "install", "--user", "--mode"],
    ["skill", "update", "--user", "--mode", "bogus"],
  ]) {
    const mr = run(modeArgs);
    assert.equal(mr.status, 3, `${modeArgs.join(" ")}: ${mr.stderr}`);
    assert.equal(JSON.parse(mr.stderr).error.type, "usage");
  }

  // Missing skill/ tree fails with config/not_configured (exit 2)
  const missingSrcRes = spawnSync(process.execPath, [BIN, "skill", "install", "--user"], {
    encoding: "utf8",
    env: { ...env, OMNIMUX_SKILL_SOURCE: path.join(dir, "missing-skill-src") },
  });
  assert.equal(missingSrcRes.status, 2, missingSrcRes.stderr);
  const missErr = JSON.parse(missingSrcRes.stderr).error;
  assert.equal(missErr.type, "config");
  assert.equal(missErr.subtype, "not_configured");
});

test("dangling symlinks are reported in status/doctor and repaired/unlinked cleanly, and --profile all -> core downgrade stays core", () => {
  const { spawnSync } = require("node:child_process");
  const BIN = path.join(__dirname, "..", "src", "bin.js");
  const tieredSrc = path.join(dir, "dangling-tiered");
  writeTieredTree(tieredSrc);
  const env = {
    ...process.env,
    OMNIMUX_CONFIG_DIR: process.env.OMNIMUX_CONFIG_DIR,
    OMNIMUX_SKILL_SOURCE: tieredSrc,
    OMNIMUX_HOME: home,
    HOME: home,
    OMNIMUX_AUTO_UPDATE: "0",
    OMNIMUX_NO_UPDATE_NOTIFIER: "1",
    OMNIMUX_NO_SKILLS_NOTIFIER: "1",
  };
  const run = (args) => spawnSync(process.execPath, [BIN, ...args], { encoding: "utf8", env });

  // Create a broken symlink in ~/.claude/skills/omnimux
  const claudeRoot = path.join(home, ".claude", "skills");
  fs.mkdirSync(claudeRoot, { recursive: true });
  const brokenLink = path.join(claudeRoot, "omnimux");
  fs.symlinkSync(path.join(dir, "deleted-target", "omnimux"), brokenLink, "dir");
  assert.ok(fs.lstatSync(brokenLink).isSymbolicLink());

  // status & doctor --offline surface dangling_link drift
  const st = skill.skillStatus();
  assert.ok(st.agent_skills.some((a) => a.path === path.resolve(brokenLink) && a.inspect.dangling === true));
  assert.ok(st.drifts.some((d) => d.reason === "dangling_link" && d.path === path.resolve(brokenLink)));

  const doc = run(["doctor", "--offline"]);
  assert.equal(doc.status, 0, doc.stderr);
  const docSkills = JSON.parse(doc.stdout).data.checks.find((c) => c.id === "skills");
  assert.equal(docSkills.status, "warn");
  assert.ok(docSkills.details.drift_count >= 1);

  // copy install over a broken symlink repairs it instead of crashing ENOENT
  const repairCopy = run(["skill", "install", "--user", "--target", "claude", "--mode", "copy"]);
  assert.equal(repairCopy.status, 0, repairCopy.stderr);
  assert.equal(fs.existsSync(path.join(brokenLink, "SKILL.md")), true);

  // uninstall cleans broken symlinks from disk
  fs.rmSync(brokenLink, { recursive: true, force: true });
  fs.symlinkSync(path.join(dir, "deleted-target", "omnimux"), brokenLink, "dir");
  const unDangling = run(["skill", "uninstall", "--user", "--target", "claude"]);
  assert.equal(unDangling.status, 0, unDangling.stderr);
  assert.throws(() => fs.lstatSync(brokenLink));

  // Empty --profile= rejects with exit 3 (usage) instead of defaulting to core
  const emptyProf = run(["skill", "install", "--user", "--profile="]);
  assert.equal(emptyProf.status, 3, emptyProf.stderr);
  assert.equal(JSON.parse(emptyProf.stderr).error.type, "usage");

  // Downgrading --profile all --mode copy -> --profile core --mode copy removes stale library dirs & prevents re-escalation
  assert.equal(run(["skill", "install", "--user", "--target", "codex", "--profile", "all", "--mode", "copy"]).status, 0);
  const codexAplus = path.join(home, ".codex", "skills", "a-plus-content");
  assert.equal(fs.existsSync(codexAplus), true);
  const downgrade = run(["skill", "install", "--user", "--target", "codex", "--profile", "core", "--mode", "copy"]);
  assert.equal(downgrade.status, 0, downgrade.stderr);
  assert.equal(fs.existsSync(codexAplus), false);
  const stAfterDown = skill.skillStatus();
  assert.equal(stAfterDown.drifts.length, 0);
  const afterDownUpdate = run(["skill", "update", "--user"]);
  assert.equal(afterDownUpdate.status, 0, afterDownUpdate.stderr);
  const codexSync = JSON.parse(afterDownUpdate.stdout).data.results.find((r) =>
    r.target_roots.some((p) => p.includes(".codex"))
  );
  assert.ok(codexSync);
  assert.deepEqual(
    codexSync.installed.map((x) => x.skill_id),
    ["omnimux", "omnimux-research"]
  );
});

test("listPackageSkills and skillStatus surface optional canonicalId and replacedBy metadata", () => {
  const src = path.join(dir, "pkg-canonical");
  fs.mkdirSync(path.join(src, "omnimux"), { recursive: true });
  fs.mkdirSync(path.join(src, "recreate-viral-video"), { recursive: true });
  fs.mkdirSync(path.join(src, "legacy-skill"), { recursive: true });
  fs.writeFileSync(
    path.join(src, "manifest.json"),
    JSON.stringify({
      version: 1,
      skills: [
        { id: "omnimux", path: "omnimux", role: "shared", required: true },
        {
          id: "recreate-viral-video",
          path: "recreate-viral-video",
          role: "business",
          tier: "core",
          requires: ["omnimux"],
          canonicalId: "replicate-viral-video",
        },
        {
          id: "legacy-skill",
          path: "legacy-skill",
          role: "business",
          tier: "library",
          requires: ["omnimux"],
          replacedBy: "recreate-viral-video",
        },
      ],
    })
  );
  fs.writeFileSync(path.join(src, "omnimux", "SKILL.md"), "---\nname: omnimux\n---\n# hub\n");
  fs.writeFileSync(path.join(src, "recreate-viral-video", "SKILL.md"), "---\nname: recreate-viral-video\n---\n# viral\n");
  fs.writeFileSync(path.join(src, "legacy-skill", "SKILL.md"), "---\nname: legacy-skill\n---\n# legacy\n");
  process.env.OMNIMUX_SKILL_SOURCE = src;

  const st = skill.skillStatus();
  assert.equal(st.success, true);
  const byId = new Map(st.catalog.map((item) => [item.id, item]));
  assert.equal(Object.hasOwn(byId.get("omnimux"), "canonical_id"), false);
  assert.equal(Object.hasOwn(byId.get("omnimux"), "replaced_by"), false);
  assert.equal(byId.get("recreate-viral-video").canonical_id, "replicate-viral-video");
  assert.equal(Object.hasOwn(byId.get("recreate-viral-video"), "replaced_by"), false);
  assert.equal(byId.get("legacy-skill").replaced_by, "recreate-viral-video");
});

test("real repository manifest surfaces canonical_id for G1-G9 and replaced_by for video-storyboard", () => {
  process.env.OMNIMUX_SKILL_SOURCE = path.join(__dirname, "..", "skill");
  const st = skill.skillStatus();
  assert.equal(st.success, true);
  assert.equal(st.catalog.length, 21);
  const byId = new Map(st.catalog.map((item) => [item.id, item]));
  assert.equal(byId.get("app-social-video").canonical_id, "app-social-video");
  assert.equal(byId.get("recreate-viral-video").canonical_id, "replicate-viral-video");
  assert.equal(byId.get("ugc-commerce-video-skill").canonical_id, "ugc-ad-replicate");
  assert.equal(byId.get("video-creation").canonical_id, "create-selling-video");
  assert.equal(byId.get("video-analysis").canonical_id, "video-hook-analysis");
  assert.equal(byId.get("video-script-creation").canonical_id, "omnimux-ecom-video-script");
  assert.equal(byId.get("video-prompt-generation").canonical_id, "video-prompt-generation");
  assert.equal(byId.get("video-storyboard").canonical_id, "video-storyboard-planning");
  assert.equal(byId.get("video-storyboard").replaced_by, "video-storyboard-planning");
  assert.equal(byId.get("video-storyboard-planning").canonical_id, "video-storyboard-planning");
  assert.equal(byId.get("slideshow-creation").canonical_id, "viral-slideshow-replicate");
  assert.equal(byId.get("product-image-set").canonical_id, "omnimux-ecom-visual-qa");
  assert.equal(byId.get("social-card").canonical_id, "social-card");
  assert.equal(byId.get("multi-angle-product-image").canonical_id, "multi-angle-product-image");
  assert.equal(byId.get("a-plus-content").canonical_id, "a-plus-content");
  assert.equal(byId.get("image-recreation").canonical_id, "image-recreation");
  assert.equal(byId.get("infographic").canonical_id, "infographic");
});
