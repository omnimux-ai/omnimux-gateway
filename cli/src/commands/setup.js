/**
 * omnimux setup — Inspect host integrations and generate/install MCP + Skill setup.
 */

const { UsageError } = require("../lib/errors");
const skillLib = require("../lib/skill");
const {
  SUPPORTED_HOSTS,
  SUPPORTED_TRANSPORTS,
  planHostSetup,
  applyHostSetup,
  runSetupCheck,
} = require("../lib/setup-hosts");

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseSetupArgs(args, globalFlags = {}) {
  const first = args[0];
  let sub = "configure";
  let startIndex = 0;
  if (first === "check" || first === "status" || first === "help") {
    sub = first;
    startIndex = 1;
  }

  const out = {
    sub,
    host: undefined,
    scope: globalFlags.project ? "project" : "user",
    transport: globalFlags.transport !== undefined ? String(globalFlags.transport) : "stdio",
    surface: globalFlags.surface !== undefined ? globalFlags.surface : undefined,
    toolsets: globalFlags.toolsets !== undefined ? globalFlags.toolsets : undefined,
    readOnly: Boolean(globalFlags.readOnly),
    printConfig: Boolean(globalFlags.printConfig),
    dryRun: Boolean(globalFlags.dryRun),
    withSkills: globalFlags.withSkills ? true : undefined,
    noSkills: Boolean(globalFlags.noSkills),
    configFile: undefined,
    baseUrl: globalFlags.baseUrl ? String(globalFlags.baseUrl) : "",
    positional: [],
  };

  for (let i = startIndex; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--host") {
      out.host = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--host=")) {
      out.host = a.slice("--host=".length);
    } else if (a === "--scope") {
      out.scope = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--scope=")) {
      out.scope = a.slice("--scope=".length);
    } else if (a === "--user") {
      out.scope = "user";
    } else if (a === "--project") {
      out.scope = "project";
    } else if (a === "--read-only") {
      out.readOnly = true;
    } else if (a === "--print-config") {
      out.printConfig = true;
    } else if (a === "--with-skills") {
      out.withSkills = true;
      out.noSkills = false;
    } else if (a === "--no-skills") {
      out.noSkills = true;
      out.withSkills = false;
    } else if (a === "--config-file") {
      out.configFile = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--config-file=")) {
      out.configFile = a.slice("--config-file=".length);
    } else if (a === "--transport") {
      out.transport = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--transport=")) {
      out.transport = a.slice("--transport=".length);
    } else if (a === "--surface") {
      out.surface = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--surface=")) {
      out.surface = a.slice("--surface=".length);
    } else if (a === "--toolsets") {
      out.toolsets = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--toolsets=")) {
      out.toolsets = a.slice("--toolsets=".length);
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown setup flag: ${a}`, { param: a });
    } else {
      out.positional.push(a);
    }
  }

  return out;
}

async function run(ctx) {
  const flags = { ...(ctx.flags || {}), ...(ctx.dryRun ? { dryRun: true } : {}) };
  const parsed = parseSetupArgs(ctx.args || [], flags);
  const cwd = process.cwd();

  if (parsed.sub === "help") {
    ctx.out.ok({
      usage:
        "omnimux setup check | omnimux setup --host <claude|codex|cursor|workbuddy|antigravity|generic> [--scope user|project] [--transport stdio|http] [--surface curated|full] [--toolsets <csv>] [--read-only] [--print-config|--dry-run|--yes]",
      hosts: SUPPORTED_HOSTS,
      transports: SUPPORTED_TRANSPORTS,
    });
    return;
  }

  if (parsed.sub === "check" || parsed.sub === "status") {
    if (parsed.positional.length) {
      throw new UsageError(`unexpected setup ${parsed.sub} argument: ${parsed.positional[0]}`);
    }
    ctx.out.ok(runSetupCheck({ cwd }));
    return;
  }

  if (parsed.positional.length) {
    throw new UsageError(
      `unknown setup subcommand "${parsed.positional[0]}" (use "setup check" or "--host <host>")`
    );
  }

  if (!parsed.host) {
    throw new UsageError(
      `--host is required (supported: ${SUPPORTED_HOSTS.join(", ")}) or run "omnimux setup check"`,
      {
        param: "--host",
        recovery: { command: "omnimux", args: ["setup", "check"] },
      }
    );
  }

  const host = String(parsed.host).trim().toLowerCase();
  const rootInfo = skillLib.resolvePackageSkillRoot();
  const defaultSkills = host !== "antigravity" && host !== "generic";
  const wantSkills = parsed.noSkills ? false : parsed.withSkills !== undefined ? parsed.withSkills : defaultSkills;

  if (parsed.dryRun || parsed.printConfig) {
    const plan = planHostSetup({
      host,
      scope: parsed.scope,
      transport: parsed.transport,
      surface: parsed.surface,
      toolsets: parsed.toolsets,
      readOnly: parsed.readOnly,
      baseUrl: parsed.baseUrl,
      configFile: parsed.configFile,
      cwd,
    });
    const skillInstallAvailable = Boolean(rootInfo.skillRoot || rootInfo.embedded);
    ctx.out.ok({
      dry_run: parsed.dryRun,
      print_config: parsed.printConfig,
      ...plan,
      skills_plan: wantSkills
        ? skillInstallAvailable
          ? {
              action: "install",
              scope: plan.scope,
              source: rootInfo.source,
            }
          : { action: "skip", reason: "standalone_binary_no_bundled_skills" }
        : { action: "skip", reason: "disabled" },
    });
    return;
  }

  const applied = applyHostSetup({
    host,
    scope: parsed.scope,
    transport: parsed.transport,
    surface: parsed.surface,
    toolsets: parsed.toolsets,
    readOnly: parsed.readOnly,
    baseUrl: parsed.baseUrl,
    configFile: parsed.configFile,
    cwd,
  });

  let skillsResult = { skipped: true, reason: "disabled" };
  if (wantSkills) {
    if (!rootInfo.skillRoot && !rootInfo.embedded) {
      skillsResult = { skipped: true, reason: "standalone_binary_no_bundled_skills" };
    } else {
      skillsResult = skillLib.installSkill({
        scope: applied.scope,
        mode: "auto",
        cwd,
      });
    }
  }

  ctx.out.ok({
    ...applied,
    skills: skillsResult,
  });
}

module.exports = { run, parseSetupArgs };
