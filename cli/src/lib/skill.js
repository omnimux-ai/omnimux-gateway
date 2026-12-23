/**
 * OmniMux CLI skill install / sync (flat Agent discovery surface).
 *
 * Package truth: <package>/skill/<skillId>/SKILL.md (+ manifest.json)
 * Agent surface: ~/.agents/skills/<skillId> or <repo>/.agents/skills/<skillId>
 *
 * Registry: ~/.config/omnimux/skill-targets.json (schema 2: one row per skill_id)
 */

const fs = require("fs");
const path = require("path");
const os = require("os");
const { configDir, isBlank } = require("./config");

const META_FILENAME = ".omnimux-skill-meta.json";
const SHARED_SKILL_ID = "omnimux";
const REGISTRY_SCHEMA = 2;
const SKILL_ID_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/;
const VALID_PROFILES = new Set(["core", "all"]);
const VALID_TARGETS = new Set(["agents", "claude", "codex", "workbuddy", "auto", "all"]);
const PKG = require("../../package.json");

function isValidSkillId(skillId) {
  return typeof skillId === "string" && SKILL_ID_RE.test(skillId) && skillId !== "." && skillId !== "..";
}

function managedSkillsRoot(scope, cwd = process.cwd(), target = "agents") {
  if (scope === "project") {
    return path.resolve(cwd, ".agents", "skills");
  }
  const home = resolveHomeDir();
  switch (target) {
    case "claude":
      return path.resolve(home, ".claude", "skills");
    case "codex":
      return path.resolve(home, ".codex", "skills");
    case "workbuddy":
      return path.resolve(home, ".workbuddy-ai", "skills");
    case "agents":
    default:
      return path.resolve(home, ".agents", "skills");
  }
}

function resolveUserTargetRoots(target = "agents") {
  const home = resolveHomeDir();
  if (target === "all") {
    return [
      { target: "agents", root: path.resolve(home, ".agents", "skills") },
      { target: "claude", root: path.resolve(home, ".claude", "skills") },
      { target: "codex", root: path.resolve(home, ".codex", "skills") },
      { target: "workbuddy", root: path.resolve(home, ".workbuddy-ai", "skills") },
    ];
  }
  if (target === "auto") {
    const roots = [{ target: "agents", root: path.resolve(home, ".agents", "skills") }];
    if (exists(path.join(home, ".claude"))) {
      roots.push({ target: "claude", root: path.resolve(home, ".claude", "skills") });
    }
    if (exists(path.join(home, ".codex"))) {
      roots.push({ target: "codex", root: path.resolve(home, ".codex", "skills") });
    }
    if (exists(path.join(home, ".workbuddy-ai"))) {
      roots.push({ target: "workbuddy", root: path.resolve(home, ".workbuddy-ai", "skills") });
    }
    return roots;
  }
  return [{ target: target || "agents", root: managedSkillsRoot("user", process.cwd(), target || "agents") }];
}

function targetPathInRoot(rootDir, skillId) {
  const id = skillId || SHARED_SKILL_ID;
  if (!isValidSkillId(id)) {
    throw new Error(`invalid skill id: ${id}`);
  }
  const root = path.resolve(rootDir);
  const candidate = path.resolve(root, id);
  if (!isStrictChildPath(root, candidate)) {
    throw new Error(`invalid skill path for id: ${id}`);
  }
  return candidate;
}

function isStrictChildPath(rootDir, targetPath) {
  const resolvedRoot = path.resolve(rootDir);
  const resolvedTarget = path.resolve(targetPath);
  const rel = path.relative(resolvedRoot, resolvedTarget);
  return rel !== "" && !rel.startsWith("..") && !path.isAbsolute(rel);
}

function exists(p) {
  try {
    fs.accessSync(p);
    return true;
  } catch {
    return false;
  }
}

function pathPresent(p) {
  try {
    fs.lstatSync(p);
    return true;
  } catch {
    return false;
  }
}

function realpathOrSelf(p) {
  try {
    return fs.realpathSync(p);
  } catch {
    return p;
  }
}

function resolveHomeDir() {
  if (!isBlank(process.env.OMNIMUX_HOME)) {
    return path.resolve(String(process.env.OMNIMUX_HOME));
  }
  if (!isBlank(process.env.HOME)) {
    return path.resolve(String(process.env.HOME));
  }
  if (!isBlank(process.env.USERPROFILE)) {
    return path.resolve(String(process.env.USERPROFILE));
  }
  return os.homedir();
}

function loadEmbeddedCoreSkills() {
  try {
    const mod = require("../data/embedded-core-skills");
    if (mod && mod.files && mod.files["SKILL.md"] && mod.skill) {
      return mod;
    }
  } catch {
    return null;
  }
  return null;
}

/**
 * Package skill root: directory containing manifest.json and skill subdirs,
 * falling back to the embedded core runtime bundle (`omnimux`) in standalone binaries.
 * @param {{ argv?: string[] }} [proc]
 */
function resolvePackageSkillRoot(proc = process) {
  if (!isBlank(process.env.OMNIMUX_SKILL_SOURCE)) {
    const skillRoot = path.resolve(String(process.env.OMNIMUX_SKILL_SOURCE));
    if (isSkillRoot(skillRoot)) {
      return { skillRoot, packageRoot: path.dirname(skillRoot), source: "env" };
    }
    return {
      skillRoot: null,
      packageRoot: null,
      source: "env",
      error: `OMNIMUX_SKILL_SOURCE is not a skill root (need manifest.json or */SKILL.md): ${skillRoot}`,
    };
  }

  const argv = Array.isArray(proc.argv) ? proc.argv : [];
  const rawArgv1 = argv[1] ? String(argv[1]) : "";
  const isCompiledBinary =
    rawArgv1.startsWith("/$bunfs/") || rawArgv1.toLowerCase().startsWith("b:/~bun/");

  if (process.env.OMNIMUX_FORCE_EMBEDDED_SKILLS !== "1" && !isCompiledBinary) {
    const fromModule = path.resolve(__dirname, "..", "..", "skill");
    if (isSkillRoot(fromModule)) {
      return {
        skillRoot: fromModule,
        packageRoot: path.resolve(__dirname, "..", ".."),
        source: "package",
      };
    }

    const argv1 = argv[1] ? realpathOrSelf(String(argv[1])) : "";
    const argv1Norm = argv1.replace(/\\/g, "/");
    const m = argv1Norm.match(/^(.*\/(?:node_modules\/)?@omnimux\/cli)(?:\/|$)/);
    if (m) {
      const packageRoot = m[1];
      const skillRoot = path.join(packageRoot, "skill");
      if (isSkillRoot(skillRoot)) {
        return { skillRoot, packageRoot, source: "argv" };
      }
    }

    if (argv1Norm.endsWith("/src/bin.js") || argv1Norm.endsWith("/cli/src/bin.js")) {
      const packageRoot = path.resolve(path.dirname(argv1), "..");
      const skillRoot = path.join(packageRoot, "skill");
      if (isSkillRoot(skillRoot)) {
        return { skillRoot, packageRoot, source: "argv" };
      }
    }
  }

  const embedded = loadEmbeddedCoreSkills();
  if (embedded) {
    return {
      skillRoot: null,
      packageRoot: null,
      source: "embedded",
      embedded,
    };
  }

  return {
    skillRoot: null,
    packageRoot: null,
    source: "missing",
    error:
      "skill tree not found next to this CLI install (use npm install -g @omnimux/cli; binary builds do not embed full skill library)",
  };
}

/** @deprecated use resolvePackageSkillRoot */
function resolvePackageSkillSource(proc = process) {
  const r = resolvePackageSkillRoot(proc);
  return {
    root: r.packageRoot,
    skillRoot: r.skillRoot,
    source: r.source,
    error: r.error,
  };
}

function isSkillRoot(dir) {
  if (!exists(dir)) return false;
  if (exists(path.join(dir, "manifest.json"))) return true;
  try {
    for (const name of fs.readdirSync(dir)) {
      if (name.startsWith(".")) continue;
      if (exists(path.join(dir, name, "SKILL.md"))) return true;
    }
  } catch {
    return false;
  }
  return false;
}

/**
 * @param {string} skillRoot
 * @returns {Array<{ id: string, path: string, role: string, tier: "core"|"library", required?: boolean, requires?: string[], canonicalId?: string, replacedBy?: string }>}
 */
function listPackageSkills(skillRoot) {
  const manifestPath = path.join(skillRoot, "manifest.json");
  if (exists(manifestPath)) {
    try {
      const raw = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
      if (raw && Array.isArray(raw.skills)) {
        return raw.skills
          .filter((s) => s && !isBlank(s.id) && !isBlank(s.path))
          .map((s) => {
            const entry = {
              id: String(s.id).trim(),
              path: String(s.path).trim(),
              role: s.role === "shared" ? "shared" : "business",
              tier: s.tier === "library" ? "library" : "core",
              required: !!s.required,
              requires: Array.isArray(s.requires) ? s.requires.map(String) : [],
            };
            if (!isBlank(s.canonicalId)) entry.canonicalId = String(s.canonicalId).trim();
            if (!isBlank(s.replacedBy)) entry.replacedBy = String(s.replacedBy).trim();
            return entry;
          });
      }
    } catch {
      // fall through to scan
    }
  }

  const out = [];
  for (const name of fs.readdirSync(skillRoot)) {
    if (name.startsWith(".") || name === "README.md" || name === "manifest.json") continue;
    const abs = path.join(skillRoot, name);
    try {
      if (!fs.statSync(abs).isDirectory()) continue;
    } catch {
      continue;
    }
    if (!exists(path.join(abs, "SKILL.md"))) continue;
    out.push({
      id: name,
      path: name,
      role: name === SHARED_SKILL_ID ? "shared" : "business",
      tier: "core",
      required: name === SHARED_SKILL_ID,
      requires: name === SHARED_SKILL_ID ? [] : [SHARED_SKILL_ID],
    });
  }
  return out.sort((a, b) => a.id.localeCompare(b.id));
}

function skillDirInPackage(skillRoot, skillPathRel) {
  return path.join(skillRoot, skillPathRel);
}

function skillTargetsPath() {
  return path.join(configDir(), "skill-targets.json");
}

/**
 * @returns {{ schema: number, targets: Array<Record<string, unknown>> }}
 */
function loadSkillTargets() {
  const p = skillTargetsPath();
  if (!exists(p)) return { schema: REGISTRY_SCHEMA, targets: [] };
  try {
    const raw = JSON.parse(fs.readFileSync(p, "utf8"));
    if (!raw || typeof raw !== "object") return { schema: REGISTRY_SCHEMA, targets: [] };
    const targets = Array.isArray(raw.targets) ? raw.targets : [];
    const schema = typeof raw.schema === "number" ? raw.schema : 1;
    return {
      schema,
      targets: targets.filter((t) => t && typeof t === "object" && !isBlank(t.path)),
    };
  } catch {
    return { schema: REGISTRY_SCHEMA, targets: [] };
  }
}

/**
 * @param {{ schema?: number, targets: Array<Record<string, unknown>> }} data
 */
function saveSkillTargets(data) {
  const dir = configDir();
  if (!exists(dir)) {
    fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  }
  const clean = {
    schema: REGISTRY_SCHEMA,
    targets: (data.targets || []).map((t) => ({
      scope: String(t.scope || "user"),
      target: t.target ? String(t.target) : undefined,
      target_root: t.target_root ? String(t.target_root) : undefined,
      profile: t.profile ? String(t.profile) : undefined,
      skill_id: String(t.skill_id || SHARED_SKILL_ID),
      path: String(t.path),
      mode: t.mode === "link" ? "link" : "copy",
      project_root: t.project_root ? String(t.project_root) : undefined,
      cli_version: t.cli_version ? String(t.cli_version) : undefined,
      updated_at: t.updated_at ? String(t.updated_at) : undefined,
    })),
  };
  fs.writeFileSync(skillTargetsPath(), JSON.stringify(clean, null, 2) + "\n", {
    mode: 0o600,
  });
  return skillTargetsPath();
}

/**
 * @param {"user"|"project"} scope
 * @param {string} skillId
 * @param {string} [cwd]
 */
function defaultTargetPath(scope, skillId, cwd = process.cwd()) {
  const id = skillId || SHARED_SKILL_ID;
  if (!isValidSkillId(id)) {
    throw new Error(`invalid skill id: ${id}`);
  }
  const root = managedSkillsRoot(scope, cwd);
  const candidate = path.resolve(root, id);
  if (!isStrictChildPath(root, candidate)) {
    throw new Error(`invalid skill path for id: ${id}`);
  }
  return candidate;
}

/**
 * True if path looks like 0.2.6 whole-tree install (hub + nested packs).
 * @param {string} targetPath
 */
function isLegacyBundleInstall(targetPath) {
  if (!exists(targetPath)) return false;
  if (exists(path.join(targetPath, "packs"))) return true;
  // Root SKILL.md that is the old hub sitting at skills/omnimux with sibling only packs
  const resolved = realpathOrSelf(targetPath);
  if (exists(path.join(resolved, "packs"))) return true;
  // Link pointing at package skill/ root (contains multiple skill dirs + no single-skill identity)
  try {
    const st = fs.lstatSync(targetPath);
    if (st.isSymbolicLink()) {
      const dest = realpathOrSelf(targetPath);
      if (exists(path.join(dest, "manifest.json"))) return true;
      if (exists(path.join(dest, "omnimux", "SKILL.md")) && exists(path.join(dest, "recreate-viral-video", "SKILL.md"))) {
        return true;
      }
      // Old package skill root: SKILL.md at root + packs/
      if (exists(path.join(dest, "SKILL.md")) && exists(path.join(dest, "packs"))) return true;
      if (exists(path.join(dest, "SKILL.md")) && exists(path.join(dest, "packs", "recreate-viral-video"))) return true;
    }
  } catch {
    /* ignore */
  }
  return false;
}

function readTargetMeta(targetPath) {
  const metaPath = path.join(targetPath, META_FILENAME);
  if (!exists(metaPath)) return null;
  try {
    return JSON.parse(fs.readFileSync(metaPath, "utf8"));
  } catch {
    return null;
  }
}

function inspectTarget(targetPath) {
  const p = path.resolve(targetPath);
  let st;
  try {
    st = fs.lstatSync(p);
  } catch {
    return { path: p, exists: false, kind: "missing", meta: null, link_target: null };
  }
  let kind = "dir";
  let linkTarget = null;
  let dangling = false;
  if (st.isSymbolicLink()) {
    kind = "link";
    try {
      linkTarget = fs.readlinkSync(p);
    } catch {
      linkTarget = null;
    }
    dangling = !exists(p);
  } else if (!st.isDirectory()) {
    kind = "other";
  }
  return {
    path: p,
    exists: true,
    kind,
    dangling,
    has_skill_md: !dangling && exists(path.join(p, "SKILL.md")),
    legacy_bundle: !dangling && isLegacyBundleInstall(p),
    meta: dangling ? null : readTargetMeta(p),
    link_target: linkTarget,
    resolved: kind === "link" ? (dangling ? null : realpathOrSelf(p)) : p,
  };
}

function removePathSync(targetPath) {
  let st;
  try {
    st = fs.lstatSync(targetPath);
  } catch {
    return;
  }
  if (st.isSymbolicLink() || st.isFile()) {
    fs.unlinkSync(targetPath);
    return;
  }
  fs.rmSync(targetPath, { recursive: true, force: true });
}

function copyDirSync(src, dest) {
  let st = null;
  try {
    st = fs.lstatSync(dest);
  } catch {
    st = null;
  }
  if (!st) {
    fs.mkdirSync(dest, { recursive: true });
  } else if (!st.isDirectory() || st.isSymbolicLink()) {
    removePathSync(dest);
    fs.mkdirSync(dest, { recursive: true });
  }
  for (const ent of fs.readdirSync(src, { withFileTypes: true })) {
    const from = path.join(src, ent.name);
    const to = path.join(dest, ent.name);
    if (ent.isDirectory()) {
      copyDirSync(from, to);
    } else if (ent.isSymbolicLink()) {
      const link = fs.readlinkSync(from);
      try {
        fs.lstatSync(to);
        removePathSync(to);
      } catch {
        /* missing */
      }
      try {
        fs.symlinkSync(link, to);
      } catch {
        if (exists(from)) fs.copyFileSync(from, to);
      }
    } else if (ent.isFile()) {
      fs.copyFileSync(from, to);
    }
  }
}

/**
 * Install embedded core runtime skill (`omnimux`) into targetPath in copy mode.
 */
function installEmbeddedCoreSkill(options, embedded) {
  const scope = options.scope;
  const skillId = embedded.skill.id;
  const targetPath = path.resolve(
    options.targetPath || defaultTargetPath(scope, skillId, options.cwd || process.cwd())
  );
  fs.mkdirSync(path.dirname(targetPath), { recursive: true });
  removePathSync(targetPath);
  fs.mkdirSync(targetPath, { recursive: true });

  for (const [relPath, content] of Object.entries(embedded.files || {})) {
    const dest = path.resolve(targetPath, relPath);
    if (!isStrictChildPath(targetPath, dest)) {
      throw new Error(`invalid embedded relative path: ${relPath}`);
    }
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.writeFileSync(dest, content, "utf8");
  }

  const cliVersion = options.cliVersion || PKG.version;
  const updatedAt = new Date().toISOString();
  const sourceRef = `embedded://skill/${skillId}`;
  fs.writeFileSync(
    path.join(targetPath, META_FILENAME),
    JSON.stringify(
      {
        skill_id: skillId,
        cli_version: cliVersion,
        mode: "copy",
        scope,
        source_skill_dir: sourceRef,
        updated_at: updatedAt,
      },
      null,
      2
    ) + "\n",
    { mode: 0o644 }
  );

  return {
    success: true,
    skill_id: skillId,
    scope,
    mode: "copy",
    path: targetPath,
    source_skill_dir: sourceRef,
    cli_version: cliVersion,
    inspect: inspectTarget(targetPath),
    _registry: {
      scope,
      target: options.target || undefined,
      target_root: options.targetRoot ? path.resolve(options.targetRoot) : path.dirname(targetPath),
      profile: options.profile || undefined,
      skill_id: skillId,
      path: targetPath,
      mode: "copy",
      project_root: scope === "project" ? path.resolve(options.cwd || process.cwd()) : undefined,
      cli_version: cliVersion,
      updated_at: updatedAt,
    },
  };
}

/**
 * Install one skill id into the Agent discovery surface.
 */
function installOneSkill(options) {
  const scope = options.scope;
  const skillId = String(options.skillId);
  const skillPathRel = String(options.skillPathRel || skillId);
  const sourceRoot = options.skillRoot;
  const srcDir = skillDirInPackage(sourceRoot, skillPathRel);
  if (!exists(path.join(srcDir, "SKILL.md"))) {
    return {
      success: false,
      skill_id: skillId,
      error: `package skill missing SKILL.md: ${srcDir}`,
    };
  }

  const targetPath = path.resolve(
    options.targetPath || defaultTargetPath(scope, skillId, options.cwd || process.cwd())
  );
  let mode = options.mode || "auto";
  if (mode === "auto") mode = "link";

  fs.mkdirSync(path.dirname(targetPath), { recursive: true });
  removePathSync(targetPath);

  let usedMode = mode;
  let warning = null;
  if (mode === "link") {
    try {
      fs.symlinkSync(srcDir, targetPath, "dir");
    } catch (err) {
      usedMode = "copy";
      warning =
        err && err.message
          ? `symlink failed (${err.message}); fell back to copy`
          : "symlink failed; fell back to copy";
      copyDirSync(srcDir, targetPath);
    }
  } else {
    copyDirSync(srcDir, targetPath);
  }

  const cliVersion = options.cliVersion || PKG.version;
  const updatedAt = new Date().toISOString();
  if (usedMode === "copy") {
    fs.writeFileSync(
      path.join(targetPath, META_FILENAME),
      JSON.stringify(
        {
          skill_id: skillId,
          cli_version: cliVersion,
          mode: usedMode,
          scope,
          source_skill_dir: srcDir,
          updated_at: updatedAt,
        },
        null,
        2
      ) + "\n",
      { mode: 0o644 }
    );
  }

  return {
    success: true,
    skill_id: skillId,
    scope,
    mode: usedMode,
    path: targetPath,
    source_skill_dir: srcDir,
    cli_version: cliVersion,
    warning,
    inspect: inspectTarget(targetPath),
    _registry: {
      scope,
      target: options.target || undefined,
      target_root: options.targetRoot ? path.resolve(options.targetRoot) : path.dirname(targetPath),
      profile: options.profile || undefined,
      skill_id: skillId,
      path: targetPath,
      mode: usedMode,
      project_root: scope === "project" ? path.resolve(options.cwd || process.cwd()) : undefined,
      cli_version: cliVersion,
      updated_at: updatedAt,
    },
  };
}

/**
 * Install package skills into one or more Agent discovery directories.
 * @param {{
 *   scope?: "user"|"project"|"custom",
 *   dir?: string,
 *   target?: "agents"|"claude"|"codex"|"workbuddy"|"auto"|"all",
 *   profile?: "core"|"all",
 *   mode?: "link"|"copy"|"auto",
 *   cwd?: string,
 *   skillIds?: string[],
 *   cliVersion?: string,
 *   proc?: NodeJS.Process,
 * }} options
 */
function installSkill(options) {
  const customDir = options.dir ? path.resolve(String(options.dir)) : "";
  const hasExplicitScope = Boolean(options.scope && options.scope !== "custom");
  if (customDir && (hasExplicitScope || options.target)) {
    return {
      success: false,
      code: "usage",
      error: "cannot combine --dir with --user, --project, or --target",
    };
  }
  if (options.scope === "project" && options.target) {
    return {
      success: false,
      code: "usage",
      error: "cannot combine --project with --target",
    };
  }
  if (options.skillIds !== undefined && (!Array.isArray(options.skillIds) || options.skillIds.length === 0)) {
    return {
      success: false,
      code: "usage",
      error: "--only requires at least one skill id",
    };
  }
  const scope = customDir ? "custom" : options.scope;
  if (!["user", "project", "custom"].includes(scope)) {
    return { success: false, code: "usage", error: "scope must be user, project, or custom (--dir)" };
  }

  const profile = options.profile ? String(options.profile).toLowerCase() : "core";
  if (!VALID_PROFILES.has(profile)) {
    return { success: false, code: "usage", error: `invalid --profile: ${profile} (expected core or all)` };
  }

  const targetName = options.target ? String(options.target).toLowerCase() : "agents";
  if (scope === "user" && !VALID_TARGETS.has(targetName)) {
    return {
      success: false,
      code: "usage",
      error: `invalid --target: ${targetName} (expected agents, claude, codex, workbuddy, auto, or all)`,
    };
  }

  const rootInfo = resolvePackageSkillRoot(options.proc || process);
  if (!rootInfo.skillRoot && !rootInfo.embedded) {
    return {
      success: false,
      code: "skill_tree_missing",
      error: rootInfo.error || "skill source missing",
      source: rootInfo,
    };
  }

  const modeRaw = options.mode === undefined ? "auto" : String(options.mode).trim().toLowerCase();
  if (!["auto", "link", "copy"].includes(modeRaw)) {
    return {
      success: false,
      code: "usage",
      error: `invalid --mode: ${options.mode} (expected link or copy)`,
    };
  }

  const cwd = options.cwd || process.cwd();
  const targetRoots =
    scope === "custom"
      ? [{ target: "dir", root: customDir }]
      : scope === "project"
        ? [{ target: "project", root: managedSkillsRoot("project", cwd) }]
        : resolveUserTargetRoots(targetName);

  const catalog = rootInfo.skillRoot ? listPackageSkills(rootInfo.skillRoot) : [rootInfo.embedded.skill];
  const catalogIds = new Set(catalog.map((s) => s.id));
  let selected;
  if (options.skillIds && options.skillIds.length) {
    const requested = options.skillIds.map(String);
    const unknown = requested.filter((id) => !catalogIds.has(id));
    if (unknown.length > 0) {
      return {
        success: false,
        code: "usage",
        error: `unknown skill id(s) in --only: ${unknown.join(", ")}; available: ${catalog.map((s) => s.id).join(", ")}`,
      };
    }
    const want = new Set(requested);
    selected = catalog.filter((s) => want.has(s.id));
    if (selected.length === 0) {
      return {
        success: false,
        code: "usage",
        error: `no matching skills for --only; available: ${catalog.map((s) => s.id).join(", ")}`,
      };
    }
  } else if (profile === "all") {
    selected = catalog;
  } else {
    selected = catalog.filter((s) => s.tier === "core");
    if (selected.length === 0) selected = catalog;
  }

  const mode = modeRaw === "copy" || modeRaw === "link" ? modeRaw : "auto";
  const installed = [];
  let legacyMigrated = false;
  const legacyPathsReplaced = new Set();

  for (const dest of targetRoots) {
    const legacyPath = targetPathInRoot(dest.root, SHARED_SKILL_ID);
    if (isLegacyBundleInstall(legacyPath)) {
      removePathSync(legacyPath);
      legacyMigrated = true;
      legacyPathsReplaced.add(legacyPath);
    }

    for (const s of selected) {
      const targetPath = targetPathInRoot(dest.root, s.id);
      const one = rootInfo.skillRoot
        ? installOneSkill({
            scope,
            target: dest.target,
            targetRoot: dest.root,
            targetPath,
            profile: options.preserveProfile || (options.skillIds && options.skillIds.length ? undefined : profile),
            skillId: s.id,
            skillPathRel: s.path,
            skillRoot: rootInfo.skillRoot,
            mode,
            cwd,
            cliVersion: options.cliVersion || PKG.version,
          })
        : installEmbeddedCoreSkill(
            {
              scope,
              target: dest.target,
              targetRoot: dest.root,
              targetPath,
              profile: options.preserveProfile || (options.skillIds && options.skillIds.length ? undefined : profile),
              cwd,
              cliVersion: options.cliVersion || PKG.version,
            },
            rootInfo.embedded
          );
      installed.push(one);
    }
  }

  const failed = installed.filter((r) => !r.success);
  const installedPaths = new Set(installed.filter((r) => r.success && r.path).map((r) => path.resolve(r.path)));
  const explicitProfileSwitch = !options.skillIds && !options.preserveProfile;
  const targetRootSet = new Set(targetRoots.map((r) => path.resolve(r.root)));
  const registry = loadSkillTargets();
  const keepOthers = registry.targets.filter((t) => {
    const rowPath = path.resolve(String(t.path));
    if (installedPaths.has(rowPath) || legacyPathsReplaced.has(rowPath)) return false;
    if (scope === "user" && String(t.scope) === "user" && !t.skill_id) return false;
    if (explicitProfileSwitch && profile === "core" && String(t.scope) === scope && t.profile === "all") {
      const tRoot = path.resolve(String(t.target_root || path.dirname(String(t.path))));
      if (targetRootSet.has(tRoot)) {
        if (isStrictChildPath(tRoot, rowPath)) removePathSync(rowPath);
        return false;
      }
    }
    return true;
  });
  for (const r of installed) {
    if (r.success && r._registry) keepOthers.push(r._registry);
  }
  saveSkillTargets({ targets: keepOthers });

  return {
    success: failed.length === 0,
    action: legacyMigrated ? "migrated_and_installed" : "installed",
    scope,
    target: scope === "user" ? targetName : scope === "project" ? "project" : "dir",
    profile: options.preserveProfile || (options.skillIds && options.skillIds.length ? "custom" : profile),
    target_roots: targetRoots.map((r) => r.root),
    mode: !rootInfo.skillRoot && rootInfo.embedded ? "copy" : mode === "auto" ? "link" : mode,
    legacy_bundle_migrated: legacyMigrated,
    source_skill_root: rootInfo.skillRoot || "embedded://skill",
    ...(rootInfo.source === "embedded"
      ? {
          note: "Installed embedded core runtime skill (omnimux). For the full 20-skill library, install via `npm install -g @omnimux/cli` or set OMNIMUX_SKILL_SOURCE.",
        }
      : {}),
    cli_version: options.cliVersion || PKG.version,
    installed: installed.map((r) => {
      const { _registry, ...rest } = r;
      return rest;
    }),
    error: failed.length ? `${failed.length} skill(s) failed` : undefined,
  };
}

function syncAllSkills(options = {}) {
  const rootInfo = resolvePackageSkillRoot(options.proc || process);
  if (!rootInfo.skillRoot && !rootInfo.embedded) {
    return {
      success: false,
      code: "skill_tree_missing",
      error: rootInfo.error || "skill source missing",
      source: rootInfo,
      results: [],
    };
  }

  if (options.target && !VALID_TARGETS.has(String(options.target).toLowerCase())) {
    return {
      success: false,
      code: "usage",
      error: `invalid --target: ${options.target}`,
      results: [],
    };
  }
  if (options.mode !== undefined && !["auto", "link", "copy"].includes(String(options.mode).trim().toLowerCase())) {
    return {
      success: false,
      code: "usage",
      error: `invalid --mode: ${options.mode} (expected link or copy)`,
      results: [],
    };
  }
  if (options.skillIds !== undefined && (!Array.isArray(options.skillIds) || options.skillIds.length === 0)) {
    return {
      success: false,
      code: "usage",
      error: "--only requires at least one skill id",
      results: [],
    };
  }

  const cwd = options.cwd || process.cwd();
  const filterDir = options.dir ? path.resolve(String(options.dir)) : "";
  const filterTarget = options.target ? String(options.target).toLowerCase() : "";
  const filterRoots = filterDir
    ? new Set([filterDir])
    : filterTarget
      ? new Set(resolveUserTargetRoots(filterTarget).map((r) => path.resolve(r.root)))
      : null;

  const scopes = filterDir
    ? ["custom"]
    : options.scopes && options.scopes.length
      ? options.scopes
      : ["user", "project", "custom"];
  const catalog = rootInfo.skillRoot ? listPackageSkills(rootInfo.skillRoot) : [rootInfo.embedded.skill];
  const catalogIds = new Set(catalog.map((s) => s.id));
  if (options.skillIds) {
    const unknown = options.skillIds.map(String).filter((id) => !catalogIds.has(id));
    if (unknown.length > 0) {
      return {
        success: false,
        code: "usage",
        error: `unknown skill id(s) in --only: ${unknown.join(", ")}; available: ${catalog.map((s) => s.id).join(", ")}`,
        results: [],
      };
    }
  }
  const coreIds = catalog.filter((s) => s.tier === "core").map((s) => s.id);
  const registry = loadSkillTargets();
  const results = [];
  const handledRoots = new Set();

  // 1. Sync registered target roots (preserving custom --dir, --target claude/codex/workbuddy, and --profile or --only subset).
  const rootGroups = new Map();
  for (const t of registry.targets) {
    const scope = String(t.scope || "user");
    if (!scopes.includes(scope)) continue;
    if (scope === "project" && t.project_root && path.resolve(String(t.project_root)) !== path.resolve(cwd)) {
      continue;
    }
    const rootDir = path.resolve(String(t.target_root || path.dirname(String(t.path))));
    if (filterRoots && !filterRoots.has(rootDir)) continue;
    const key = `${scope}:${rootDir}`;
    if (!rootGroups.has(key)) {
      rootGroups.set(key, {
        scope,
        rootDir,
        target: t.target || (scope === "user" ? "agents" : scope),
        mode: t.mode === "copy" ? "copy" : "link",
        profile: t.profile === "all" ? "all" : t.profile === "core" ? "core" : null,
        installedIds: new Set(),
      });
    } else {
      const g = rootGroups.get(key);
      if (t.mode === "copy") g.mode = "copy";
      if (t.profile === "all") g.profile = "all";
      else if (t.profile === "core" && g.profile !== "all") g.profile = "core";
    }
    if (t.skill_id && catalogIds.has(String(t.skill_id))) {
      rootGroups.get(key).installedIds.add(String(t.skill_id));
    }
  }

  for (const group of rootGroups.values()) {
    handledRoots.add(group.rootDir);
    const useStandardUserRoot =
      group.scope === "user" &&
      VALID_TARGETS.has(group.target) &&
      group.rootDir === managedSkillsRoot("user", cwd, group.target);
    const installOpts = {
      scope: group.scope === "project" ? "project" : useStandardUserRoot ? "user" : "custom",
      dir: group.scope === "project" || useStandardUserRoot ? undefined : group.rootDir,
      target: useStandardUserRoot ? group.target : undefined,
      mode: options.mode === "copy" || options.mode === "link" ? options.mode : group.mode,
      cwd,
      cliVersion: options.cliVersion || PKG.version,
      proc: options.proc,
    };
    if (options.skillIds) {
      installOpts.skillIds = options.skillIds;
    } else if (options.profile) {
      installOpts.profile = options.profile;
    } else if (group.profile === "all") {
      installOpts.profile = "all";
    } else if (group.profile === "core") {
      installOpts.skillIds = [...new Set([...coreIds, ...group.installedIds])];
      installOpts.preserveProfile = "core";
    } else if (group.installedIds.size > 0) {
      installOpts.skillIds = [...group.installedIds];
    } else {
      installOpts.profile = "core";
    }
    results.push(installSkill(installOpts));
  }

  // 2. Discover unregistered installations in standard user/project directories or explicit --dir.
  const discoveredChecks = [];
  if (filterDir) {
    discoveredChecks.push({ scope: "custom", target: "dir", root: filterDir });
  } else {
    if (scopes.includes("user")) {
      for (const entry of resolveUserTargetRoots("all")) {
        discoveredChecks.push({ scope: "user", target: entry.target, root: entry.root });
      }
    }
    if (scopes.includes("project")) {
      discoveredChecks.push({ scope: "project", target: "project", root: managedSkillsRoot("project", cwd) });
    }
  }

  for (const item of discoveredChecks) {
    const rootDir = path.resolve(item.root);
    if (handledRoots.has(rootDir)) continue;
    if (filterRoots && !filterRoots.has(rootDir)) continue;
    const legacy = targetPathInRoot(rootDir, SHARED_SKILL_ID);
    const hasLegacy = isLegacyBundleInstall(legacy);
    const existingIds = catalog.filter((s) => pathPresent(targetPathInRoot(rootDir, s.id))).map((s) => s.id);
    if (!hasLegacy && existingIds.length === 0) continue;

    handledRoots.add(rootDir);
    const installOpts = {
      scope: item.scope,
      dir: item.scope === "custom" ? rootDir : undefined,
      target: item.scope === "user" ? item.target : undefined,
      mode: options.mode === "copy" || options.mode === "link" ? options.mode : "auto",
      cwd,
      cliVersion: options.cliVersion || PKG.version,
      proc: options.proc,
    };
    if (options.skillIds) {
      installOpts.skillIds = options.skillIds;
    } else if (options.profile) {
      installOpts.profile = options.profile;
    } else if (existingIds.length === catalog.length) {
      installOpts.profile = "all";
    } else if (hasLegacy || coreIds.some((id) => existingIds.includes(id))) {
      installOpts.skillIds = [...new Set([...coreIds, ...existingIds])];
      installOpts.preserveProfile = "core";
    } else {
      installOpts.skillIds = existingIds;
    }
    results.push(installSkill(installOpts));
  }

  const failed = results.filter((r) => !r.success);
  return {
    success: failed.length === 0,
    code: failed.length ? failed[0].code : undefined,
    action: "synced",
    source_skill_root: rootInfo.skillRoot,
    cli_version: options.cliVersion || PKG.version,
    results,
    error: failed.length ? `${failed.length} scope(s) failed` : undefined,
  };
}

function skillStatus(options = {}) {
  const rootInfo = resolvePackageSkillRoot(options.proc || process);
  const cwd = options.cwd || process.cwd();
  const catalog = rootInfo.skillRoot
    ? listPackageSkills(rootInfo.skillRoot)
    : rootInfo.embedded
      ? [rootInfo.embedded.skill]
      : [];
  const registry = loadSkillTargets();

  const rootsToScan = [
    { scope: "user", target: "agents", root: managedSkillsRoot("user", cwd, "agents") },
    { scope: "user", target: "claude", root: managedSkillsRoot("user", cwd, "claude") },
    { scope: "user", target: "codex", root: managedSkillsRoot("user", cwd, "codex") },
    { scope: "user", target: "workbuddy", root: managedSkillsRoot("user", cwd, "workbuddy") },
    { scope: "project", target: "project", root: managedSkillsRoot("project", cwd) },
  ];

  const agentSkills = [];
  const seenPaths = new Set();

  for (const loc of rootsToScan) {
    for (const s of catalog.length ? catalog : [{ id: SHARED_SKILL_ID }]) {
      const p = targetPathInRoot(loc.root, s.id);
      const insp = inspectTarget(p);
      if (insp.exists || insp.legacy_bundle) {
        seenPaths.add(path.resolve(p));
        agentSkills.push({
          skill_id: s.id,
          scope: loc.scope,
          target: loc.target,
          path: p,
          inspect: insp,
        });
      }
    }
  }

  // Also surface registry rows whose path differs (e.g., --dir custom installs)
  for (const t of registry.targets) {
    const p = path.resolve(String(t.path));
    if (seenPaths.has(p)) continue;
    seenPaths.add(p);
    agentSkills.push({
      skill_id: t.skill_id || "(unknown)",
      scope: t.scope,
      target: t.target || undefined,
      path: p,
      inspect: inspectTarget(p),
      from_registry: true,
    });
  }

  const drifts = [];
  for (const a of agentSkills) {
    const insp = a.inspect;
    if (!insp || !insp.exists) continue;
    if (insp.legacy_bundle) {
      drifts.push({
        path: a.path,
        skill_id: a.skill_id,
        reason: "legacy_bundle_install",
        hint: "run: omnimux skill install --" + (a.scope === "custom" ? "dir " + path.dirname(a.path) : a.scope),
      });
      continue;
    }
    if (insp.dangling) {
      drifts.push({
        path: a.path,
        skill_id: a.skill_id,
        reason: "dangling_link",
        link_target: insp.link_target,
        hint: "run: omnimux skill update",
      });
      continue;
    }
    if (insp.kind === "link" && rootInfo.skillRoot) {
      const expected = path.join(rootInfo.skillRoot, String(a.skill_id));
      if (insp.resolved && realpathOrSelf(insp.resolved) !== realpathOrSelf(expected)) {
        const ok = catalog.some(
          (s) => realpathOrSelf(path.join(rootInfo.skillRoot, s.path)) === realpathOrSelf(insp.resolved)
        );
        if (!ok) {
          drifts.push({
            path: a.path,
            skill_id: a.skill_id,
            reason: "link_target_not_in_package",
            resolved: insp.resolved,
          });
        }
      }
    }
    const metaVer = insp.meta && insp.meta.cli_version;
    if (metaVer && metaVer !== PKG.version) {
      drifts.push({
        path: a.path,
        skill_id: a.skill_id,
        reason: "copy_version_behind",
        installed_cli_version: metaVer,
        current_cli_version: PKG.version,
      });
    }
  }

  return {
    success: true,
    cli_version: PKG.version,
    registry_schema: registry.schema,
    package_skill: {
      skillRoot: rootInfo.skillRoot,
      packageRoot: rootInfo.packageRoot,
      source: rootInfo.source,
      ...(rootInfo.error ? { error: rootInfo.error } : {}),
    },
    catalog: catalog.map((s) => ({
      id: s.id,
      role: s.role,
      tier: s.tier,
      requires: s.requires,
      ...(s.canonicalId ? { canonical_id: s.canonicalId } : {}),
      ...(s.replacedBy ? { replaced_by: s.replacedBy } : {}),
    })),
    agent_skills: agentSkills,
    drifts,
    recommendation:
      drifts.some((d) => d.reason === "legacy_bundle_install")
        ? "Legacy whole-tree install detected. Run: omnimux skill install --user and/or --project"
        : drifts.length
          ? "Run: omnimux skill update"
          : agentSkills.length === 0
            ? "Run: omnimux skill install --user   (or --project / --dir <path>)"
            : undefined,
  };
}

/**
 * Read a package skill's SKILL.md (version-locked to this CLI install).
 * Binary-only installs without an adjacent skill/ tree fail with a typed error
 * payload (caller should throw ConfigError/ApiError from the command layer).
 *
 * @param {string} skillId
 * @param {{ proc?: NodeJS.Process, cwd?: string }} [options]
 * @returns {{ success: true, skill_id: string, path: string, content: string, cli_version: string } | { success: false, error: string, code: string }}
 */
function readSkill(skillId, options = {}) {
  const id = String(skillId || "").trim();
  if (!id) {
    return { success: false, error: "skill id is required", code: "missing_id" };
  }
  const rootInfo = resolvePackageSkillRoot(options.proc || process);
  if (!rootInfo.skillRoot && !rootInfo.embedded) {
    return {
      success: false,
      error:
        rootInfo.error ||
        "skill tree not found next to this CLI install (binary builds embed core omnimux only unless npm install -g @omnimux/cli is used)",
      code: "skill_tree_missing",
      package_skill: rootInfo,
    };
  }
  if (!rootInfo.skillRoot && rootInfo.embedded) {
    if (id !== rootInfo.embedded.skill.id) {
      return {
        success: false,
        error: `skill "${id}" is not embedded in standalone binary builds; install via npm install -g @omnimux/cli or set OMNIMUX_SKILL_SOURCE`,
        code: "unknown_skill",
        available: [rootInfo.embedded.skill.id],
      };
    }
    return {
      success: true,
      skill_id: id,
      path: `embedded://skill/${rootInfo.embedded.skill.path}/SKILL.md`,
      content: rootInfo.embedded.files["SKILL.md"],
      cli_version: PKG.version,
      package_skill_source: rootInfo.source,
    };
  }
  const catalog = listPackageSkills(rootInfo.skillRoot);
  const entry = catalog.find((s) => s.id === id);
  if (!entry) {
    return {
      success: false,
      error: `unknown skill id: ${id}`,
      code: "unknown_skill",
      available: catalog.map((s) => s.id),
    };
  }
  const skillMd = path.join(rootInfo.skillRoot, entry.path, "SKILL.md");
  if (!exists(skillMd)) {
    return {
      success: false,
      error: `SKILL.md missing for ${id}`,
      code: "missing_skill_md",
      path: skillMd,
    };
  }
  let content;
  try {
    content = fs.readFileSync(skillMd, "utf8");
  } catch (err) {
    return {
      success: false,
      error: err && err.message ? err.message : "failed to read SKILL.md",
      code: "read_failed",
      path: skillMd,
    };
  }
  return {
    success: true,
    skill_id: id,
    path: skillMd,
    content,
    cli_version: PKG.version,
    package_skill_source: rootInfo.source,
  };
}

/**
 * Uninstall all skills for a scope (or selected skill_ids).
 * @param {"user"|"project"|"custom"} scope
 * @param {{ cwd?: string, dir?: string, target?: string, skillId?: string, skillIds?: string[], proc?: NodeJS.Process }} [options]
 */
function uninstallSkill(scope, options = {}) {
  const cwd = options.cwd || process.cwd();
  const customDir = options.dir ? path.resolve(String(options.dir)) : "";
  const hasExplicitScope = Boolean(scope && scope !== "custom");
  if (customDir && (hasExplicitScope || options.target)) {
    return {
      success: false,
      code: "usage",
      action: "uninstalled",
      scope: "custom",
      error: "cannot combine --dir with --user, --project, or --target",
      removed: [],
    };
  }
  if (scope === "project" && options.target) {
    return {
      success: false,
      code: "usage",
      action: "uninstalled",
      scope: "project",
      error: "cannot combine --project with --target",
      removed: [],
    };
  }
  const effectiveScope = customDir ? "custom" : scope;
  let requestedIds = null;
  if (options.skillIds !== undefined) {
    if (!Array.isArray(options.skillIds) || options.skillIds.length === 0) {
      return {
        success: false,
        code: "usage",
        action: "uninstalled",
        scope: effectiveScope,
        error: "--only requires at least one skill id",
        removed: [],
      };
    }
    requestedIds = options.skillIds.map(String);
  } else if (options.skillId !== undefined) {
    const single = String(options.skillId).trim();
    if (!single) {
      return {
        success: false,
        code: "usage",
        action: "uninstalled",
        scope: effectiveScope,
        error: "--only requires at least one skill id",
        removed: [],
      };
    }
    requestedIds = [single];
  }
  if (requestedIds) {
    for (const id of requestedIds) {
      if (!isValidSkillId(id)) {
        return {
          success: false,
          code: "usage",
          action: "uninstalled",
          scope: effectiveScope,
          error: `invalid skill id: ${id}`,
          removed: [],
        };
      }
    }
  }

  const rootInfo = resolvePackageSkillRoot(options.proc || process);
  const catalog = rootInfo.skillRoot ? listPackageSkills(rootInfo.skillRoot) : [];

  const targetName = options.target ? String(options.target).toLowerCase() : "";
  let roots;
  if (effectiveScope === "custom") {
    roots = [customDir];
  } else if (effectiveScope === "project") {
    roots = [managedSkillsRoot("project", cwd)];
  } else if (targetName) {
    if (!VALID_TARGETS.has(targetName)) {
      return {
        success: false,
        code: "usage",
        action: "uninstalled",
        scope: effectiveScope,
        error: `invalid --target: ${targetName}`,
        removed: [],
      };
    }
    roots = resolveUserTargetRoots(targetName).map((r) => r.root);
  } else {
    const regUserRoots = loadSkillTargets()
      .targets.filter((t) => String(t.scope) === "user")
      .map((t) => path.resolve(String(t.target_root || path.dirname(String(t.path)))));
    roots = [...new Set([managedSkillsRoot("user", cwd, "agents"), ...regUserRoots])];
  }

  const rootSet = new Set(roots.map((r) => path.resolve(r)));
  let ids;
  if (requestedIds) {
    ids = requestedIds;
  } else if (catalog.length) {
    ids = catalog.map((s) => s.id);
  } else {
    const trackedIds = loadSkillTargets()
      .targets.filter((t) => {
        const tRoot = path.resolve(String(t.target_root || path.dirname(String(t.path))));
        return String(t.scope) === effectiveScope && rootSet.has(tRoot) && t.skill_id;
      })
      .map((t) => String(t.skill_id));
    ids = [...new Set([SHARED_SKILL_ID, ...trackedIds])];
  }

  const removed = [];
  for (const skillsRoot of roots) {
    for (const id of ids) {
      if (!isValidSkillId(id)) continue;
      const p = targetPathInRoot(skillsRoot, id);
      if (!isStrictChildPath(skillsRoot, p)) continue;
      if (pathPresent(p) || isLegacyBundleInstall(p)) {
        removePathSync(p);
        removed.push(p);
      }
    }
    if (!requestedIds || requestedIds.includes(SHARED_SKILL_ID)) {
      const legacy = targetPathInRoot(skillsRoot, SHARED_SKILL_ID);
      if (isStrictChildPath(skillsRoot, legacy) && pathPresent(legacy)) {
        removePathSync(legacy);
        if (!removed.includes(legacy)) removed.push(legacy);
      }
    }
  }

  const removedSet = new Set(removed.map((p) => path.resolve(p)));
  const requestedSet = requestedIds ? new Set(requestedIds) : null;
  const registry = loadSkillTargets();
  registry.targets = registry.targets.filter((t) => {
    const tPath = path.resolve(String(t.path));
    if (removedSet.has(tPath)) return false;
    const tRoot = path.resolve(String(t.target_root || path.dirname(String(t.path))));
    if (String(t.scope) !== effectiveScope) return true;
    if (requestedSet) {
      return !(rootSet.has(tRoot) && requestedSet.has(String(t.skill_id)));
    }
    if (effectiveScope === "project" && t.project_root) {
      return path.resolve(String(t.project_root)) !== path.resolve(cwd);
    }
    if (rootSet.has(tRoot)) return false;
    return true;
  });
  saveSkillTargets(registry);

  return {
    success: true,
    action: "uninstalled",
    scope: effectiveScope,
    removed,
  };
}

module.exports = {
  META_FILENAME,
  SHARED_SKILL_ID,
  REGISTRY_SCHEMA,
  DEFAULT_SKILL_DIR_NAME: SHARED_SKILL_ID,
  resolveHomeDir,
  resolvePackageSkillRoot,
  resolvePackageSkillSource,
  listPackageSkills,
  loadSkillTargets,
  saveSkillTargets,
  managedSkillsRoot,
  resolveUserTargetRoots,
  targetPathInRoot,
  defaultTargetPath,
  isLegacyBundleInstall,
  inspectTarget,
  installSkill,
  installOneSkill,
  syncAllSkills,
  skillStatus,
  readSkill,
  uninstallSkill,
  copyDirSync,
};
