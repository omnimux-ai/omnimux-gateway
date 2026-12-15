/**
 * omnimux skill — install / update / status / read for AI editor skills (flat surface).
 *
 * Scope:
 *   --user                     ~/.agents/skills/<skillId> (or --target claude|codex|workbuddy|auto|all)
 *   --project                  <cwd>/.agents/skills/<skillId>
 *   --dir <path>               explicit custom skills directory
 *
 * Profile:
 *   --profile=core|all         core (default: 9 essential skills) | all (20 skills)
 *   --only=id1,id2             install explicit subset (overrides --profile)
 *
 * Mode:
 *   --mode=link  (default) symlink each skill -> package skill/<id>
 *   --mode=copy  full copy + .omnimux-skill-meta.json
 */

const { printJson, UsageError } = require("../lib/output");
const { ApiError, ConfigError } = require("../lib/errors");
const skill = require("../lib/skill");

function emitOk(ctx, data) {
  if (ctx.out) ctx.out.ok(data);
  else printJson(data, ctx.flags);
}

function failIfUnsuccessful(result, fallbackMessage) {
  if (result && result.success === false) {
    if (result.code === "usage") {
      throw new UsageError(String(result.error || fallbackMessage || "invalid skill arguments"), {
        subtype: "invalid_argument",
      });
    }
    if (result.code === "skill_tree_missing") {
      throw new ConfigError(String(result.error || "skill tree missing next to CLI install"), {
        subtype: "not_configured",
        hint: "install via `npm install -g @omnimux/cli` or set OMNIMUX_SKILL_SOURCE=/path/to/cli/skill",
        recovery: { command: "npm", args: ["install", "-g", "@omnimux/cli"] },
      });
    }
    throw new ApiError(
      String((result && result.error) || fallbackMessage || "skill operation failed"),
      { subtype: "upstream" }
    );
  }
}

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

/**
 * @param {string[]} args
 * @param {Record<string, unknown>} flags
 */
function parseSkillArgs(args, flags) {
  const out = {
    sub: args[0] || "status",
    scope: null,
    target: flags.target ? String(flags.target).trim().toLowerCase() : null,
    dir: flags.dir ? String(flags.dir).trim() : null,
    profile: flags.profile ? String(flags.profile).trim().toLowerCase() : null,
    mode: flags.mode || "auto",
    force: !!flags.force,
    only: null,
    rest: [],
  };
  let seenUser = Boolean(flags.user);
  let seenProject = Boolean(flags.project);
  let seenDir = flags.dir !== undefined;
  let seenTarget = flags.target !== undefined;
  let seenMode = Boolean(flags.modeProvided || flags.mode !== undefined);
  let seenProfile = flags.profile !== undefined;
  let seenOnly = flags.only !== undefined;

  for (let i = 1; i < args.length; i++) {
    const a = args[i];
    if (a === "--user") {
      seenUser = true;
      out.scope = "user";
    } else if (a === "--project") {
      seenProject = true;
      out.scope = "project";
    } else if (a === "--force") out.force = true;
    else if (a.startsWith("--mode=")) {
      seenMode = true;
      out.mode = a.slice("--mode=".length).trim().toLowerCase();
    } else if (a === "--mode") {
      seenMode = true;
      out.mode = String(takeValue(args, i++, "--mode")).trim().toLowerCase();
    } else if (a.startsWith("--target=")) {
      seenTarget = true;
      out.target = a.slice("--target=".length).trim().toLowerCase();
    } else if (a === "--target") {
      seenTarget = true;
      out.target = String(takeValue(args, i++, "--target")).trim().toLowerCase();
    } else if (a.startsWith("--dir=")) {
      seenDir = true;
      out.dir = a.slice("--dir=".length).trim();
    } else if (a === "--dir") {
      seenDir = true;
      out.dir = String(takeValue(args, i++, "--dir")).trim();
    } else if (a.startsWith("--profile=")) {
      seenProfile = true;
      out.profile = a.slice("--profile=".length).trim().toLowerCase();
    } else if (a === "--profile") {
      seenProfile = true;
      out.profile = String(takeValue(args, i++, "--profile")).trim().toLowerCase();
    } else if (a.startsWith("--only=")) {
      seenOnly = true;
      out.only = a
        .slice("--only=".length)
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
    } else if (a === "--only") {
      seenOnly = true;
      out.only = String(takeValue(args, i++, "--only"))
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for skill: ${a}`, { param: a });
    } else out.rest.push(a);
  }
  if (flags.user) out.scope = "user";
  if (flags.project) out.scope = "project";
  if (flags.modeProvided || flags.mode !== undefined) {
    out.mode = String(flags.mode || "").trim().toLowerCase();
  }
  if (flags.only !== undefined) {
    out.only = String(flags.only)
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
  }
  if (seenUser && seenProject) {
    throw new UsageError("cannot combine --user and --project", { param: "--user" });
  }
  if (seenDir && !out.dir) {
    throw new UsageError("--dir requires a non-empty path", { param: "--dir" });
  }
  if (seenDir && (seenUser || seenProject || seenTarget)) {
    throw new UsageError("cannot combine --dir with --user, --project, or --target", { param: "--dir" });
  }
  if (seenProject && seenTarget) {
    throw new UsageError("cannot combine --project with --target", { param: "--target" });
  }
  if (seenMode && !["link", "copy"].includes(String(out.mode || ""))) {
    throw new UsageError(
      `invalid --mode: ${out.mode || ""} (expected link or copy)`,
      { param: "--mode" }
    );
  }
  if (seenOnly && (!out.only || out.only.length === 0)) {
    throw new UsageError("--only requires at least one skill id", { param: "--only" });
  }
  if (seenProfile && !["core", "all"].includes(out.profile || "")) {
    throw new UsageError(`invalid --profile: ${out.profile || ""} (expected core or all)`, { param: "--profile" });
  }
  if (seenTarget && (!out.target || !["agents", "claude", "codex", "workbuddy", "auto", "all"].includes(out.target))) {
    throw new UsageError(
      `invalid --target: ${out.target || ""} (expected agents, claude, codex, workbuddy, auto, or all)`,
      { param: "--target" }
    );
  }
  return out;
}

/**
 * @param {{ flags: Record<string, unknown>, args: string[] }} ctx
 */
async function run(ctx) {
  const parsed = parseSkillArgs(ctx.args || [], ctx.flags || {});
  const sub = String(parsed.sub || "status").toLowerCase();

  if (sub === "status" || sub === "list") {
    emitOk(ctx, skill.skillStatus({ cwd: process.cwd() }));
    return;
  }

  if (sub === "read") {
    const skillId = (parsed.rest && parsed.rest[0]) || "";
    if (!skillId) {
      throw new UsageError("usage: omnimux skill read <skillId>", {
        recovery: { command: "omnimux", args: ["skill", "list"] },
      });
    }
    const result = skill.readSkill(skillId, { cwd: process.cwd() });
    if (!result.success) {
      if (result.code === "skill_tree_missing") {
        throw new ConfigError(result.error, {
          subtype: "not_configured",
          hint: "install the npm package so skill/ ships next to the CLI, or set OMNIMUX_SKILL_SOURCE",
          recovery: {
            command: "omnimux",
            args: ["update", "--check"],
          },
        });
      }
      if (result.code === "unknown_skill" || result.code === "missing_id") {
        throw new UsageError(result.error, {
          subtype: "invalid_argument",
          recovery: { command: "omnimux", args: ["skill", "list"] },
        });
      }
      throw new ApiError(result.error || "skill read failed", { subtype: "upstream" });
    }
    emitOk(ctx, result);
    return;
  }

  if (sub === "install") {
    if (!parsed.scope && !parsed.dir) {
      throw new UsageError(
        "skill install requires --user, --project, or --dir <path>",
        {
          hint: "pass --user, --project, or --dir <path>",
          recovery: { command: "omnimux", args: ["skill", "install", "--user"] },
        }
      );
    }
    const result = skill.installSkill({
      scope: parsed.dir ? "custom" : parsed.scope,
      dir: parsed.dir || undefined,
      target: parsed.target || undefined,
      profile: parsed.profile || undefined,
      mode: parsed.mode === "copy" || parsed.mode === "link" ? parsed.mode : "auto",
      cwd: process.cwd(),
      skillIds: parsed.only || undefined,
    });
    failIfUnsuccessful(result, "skill install failed");
    emitOk(ctx, result);
    return;
  }

  if (sub === "update" || sub === "sync") {
    const scopes = parsed.dir ? ["custom"] : parsed.scope ? [parsed.scope] : undefined;
    const synced = skill.syncAllSkills({
      scopes,
      dir: parsed.dir || undefined,
      target: parsed.target || undefined,
      profile: parsed.profile || undefined,
      mode: parsed.mode === "copy" || parsed.mode === "link" ? parsed.mode : undefined,
      cwd: process.cwd(),
      includeDiscovered: true,
      skillIds: parsed.only || undefined,
    });
    if ((parsed.scope || parsed.dir) && synced.success && synced.results.length === 0) {
      const fallback = skill.installSkill({
        scope: parsed.dir ? "custom" : parsed.scope,
        dir: parsed.dir || undefined,
        target: parsed.target || undefined,
        profile: parsed.profile || undefined,
        mode: parsed.mode === "copy" || parsed.mode === "link" ? parsed.mode : "auto",
        cwd: process.cwd(),
        skillIds: parsed.only || undefined,
      });
      failIfUnsuccessful(fallback, "skill update failed");
      emitOk(ctx, {
        success: true,
        action: "synced",
        source_skill_root: fallback.source_skill_root,
        cli_version: fallback.cli_version,
        results: [fallback],
      });
      return;
    }
    failIfUnsuccessful(synced, "skill sync failed");
    emitOk(ctx, synced);
    return;
  }

  if (sub === "uninstall" || sub === "remove") {
    if (!parsed.scope && !parsed.dir) {
      throw new UsageError("skill uninstall requires --user, --project, or --dir <path>");
    }
    const result = skill.uninstallSkill(parsed.dir ? "custom" : parsed.scope, {
      cwd: process.cwd(),
      dir: parsed.dir || undefined,
      target: parsed.target || undefined,
      skillIds: parsed.only || undefined,
    });
    failIfUnsuccessful(result, "skill uninstall failed");
    emitOk(ctx, result);
    return;
  }

  throw new UsageError(
    `unknown skill subcommand: ${sub}`,
    {
      hint: "status|list|read|install|update|uninstall",
      recovery: { command: "omnimux", args: ["skill", "status"] },
    }
  );
}

module.exports = { run, parseSkillArgs };
