#!/usr/bin/env node
// Guard and status helper for @omnimux/cli releases.
//
// Subcommands:
//   node scripts/ops/cli-release-guard.mjs preflight [--version X.Y.Z] [--check-main-ancestry] [--event <name>] [--dry-run] [--skip-release-check] [--json]
//   node scripts/ops/cli-release-guard.mjs npm-policy --tgz <path> --version <ver> [--channel stable|beta] [--json]
//   node scripts/ops/cli-release-guard.mjs status [--offline] [--base-ref <ref>] [--json]

import { createHash } from 'node:crypto'
import { spawnSync } from 'node:child_process'
import { existsSync, readFileSync, realpathSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

export const EXPECTED_RELEASE_REPO = 'omnimux-ai/omnimux-gateway'
export const EXPECTED_PACKAGE_NAME = '@omnimux/cli'
export const EXPECTED_REPO_URL = 'git+https://github.com/omnimux-ai/omnimux-gateway.git'
export const EXPECTED_RELEASE_ASSETS = [
  'omnimux-darwin-arm64',
  'omnimux-darwin-x64',
  'omnimux-linux-x64',
  'omnimux-windows-x64.exe',
  'SHA256SUMS',
  'install.sh',
  'install.ps1',
]

const CLI_VERSION_RE =
  /^(?:cli-v)?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-beta\.(0|[1-9]\d*))?$/
const CHANGELOG_HEADING_RE =
  /^##\s+\[?([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?)\]?(?=$|\s|[-–—(])/

const USER_FACING_PREFIXES = ['cli/src/', 'cli/skill/', 'cli/plugin/', 'cli/scripts/', 'cli/docs/']
const USER_FACING_FILES = new Set(['cli/package.json'])

/**
 * Parse a CLI release version (`X.Y.Z`, `X.Y.Z-beta.N`, or `cli-v...` tag form).
 * Returns null if the string is not a valid stable or beta CLI version.
 */
export function parseCliVersion(raw) {
  if (typeof raw !== 'string') return null
  const trimmed = raw.trim()
  const match = trimmed.match(CLI_VERSION_RE)
  if (!match) return null

  const [, majorStr, minorStr, patchStr, betaStr] = match
  const beta = betaStr !== undefined ? Number(betaStr) : null
  const version = beta !== null ? `${majorStr}.${minorStr}.${patchStr}-beta.${beta}` : `${majorStr}.${minorStr}.${patchStr}`

  return {
    raw: trimmed,
    version,
    tag: `cli-v${version}`,
    channel: beta !== null ? 'beta' : 'stable',
    npmDistTag: beta !== null ? 'beta' : 'latest',
    isPrerelease: beta !== null,
    major: Number(majorStr),
    minor: Number(minorStr),
    patch: Number(patchStr),
    beta,
  }
}

function normalizeParsedVersion(input) {
  if (typeof input === 'string') {
    const parsed = parseCliVersion(input)
    if (!parsed) throw new Error(`Invalid CLI version: ${input}`)
    return parsed
  }
  if (
    input &&
    typeof input === 'object' &&
    Number.isInteger(input.major) &&
    Number.isInteger(input.minor) &&
    Number.isInteger(input.patch)
  ) {
    return input
  }
  throw new Error(`Invalid CLI version object: ${String(input)}`)
}

/**
 * Compare two CLI versions (strings or parsed objects) per semver precedence.
 * Returns -1, 0, or 1.
 */
export function compareCliVersions(a, b) {
  const va = normalizeParsedVersion(a)
  const vb = normalizeParsedVersion(b)

  for (const key of ['major', 'minor', 'patch']) {
    if (va[key] !== vb[key]) return va[key] < vb[key] ? -1 : 1
  }

  const ba = va.beta ?? null
  const bb = vb.beta ?? null
  if (ba === bb) return 0
  // Stable release sorts above prerelease for the same major.minor.patch.
  if (ba === null) return 1
  if (bb === null) return -1
  return ba < bb ? -1 : 1
}

/**
 * Verify that `changelogText` has a `## <version>` heading with at least one
 * non-empty change entry beneath it before the next `##` heading.
 */
export function hasChangelogSection(changelogText, version) {
  if (typeof changelogText !== 'string') return false
  const parsed = parseCliVersion(version)
  if (!parsed) return false

  const lines = changelogText.split(/\r?\n/)
  let inSection = false

  for (const line of lines) {
    const headingMatch = line.match(CHANGELOG_HEADING_RE)
    if (line.startsWith('## ')) {
      if (inSection) return false
      if (headingMatch && headingMatch[1] === parsed.version) {
        inSection = true
      }
      continue
    }
    if (!inSection) continue

    const trimmed = line.trim()
    if (!trimmed) continue
    if (/^#{1,6}\s/.test(trimmed)) continue
    if (/^<!--.*-->$/.test(trimmed)) continue
    if (/^---+$/.test(trimmed)) continue
    return true
  }

  return false
}

/**
 * Validate `cli/package.json` metadata invariants needed for OIDC provenance
 * and consistent package identity.
 */
export function validatePackageMetadata(pkg, expectedVersion) {
  const errors = []
  const parsed = parseCliVersion(expectedVersion)
  if (!parsed) {
    errors.push(`Invalid expected version: ${String(expectedVersion)}`)
    return { ok: false, errors }
  }
  if (!pkg || typeof pkg !== 'object') {
    errors.push('cli/package.json must be a JSON object')
    return { ok: false, errors }
  }

  if (pkg.name !== EXPECTED_PACKAGE_NAME) {
    errors.push(`Expected package name ${EXPECTED_PACKAGE_NAME}, got ${String(pkg.name)}`)
  }
  if (pkg.version !== parsed.version) {
    errors.push(`cli/package.json version ${String(pkg.version)} does not match ${parsed.version}`)
  }

  const repo = pkg.repository
  if (!repo || typeof repo !== 'object') {
    errors.push('cli/package.json repository field must be an object')
  } else {
    if (repo.type !== undefined && repo.type !== 'git') {
      errors.push(`Expected repository.type "git", got ${String(repo.type)}`)
    }
    if (repo.url !== EXPECTED_REPO_URL) {
      errors.push(`Expected repository.url ${EXPECTED_REPO_URL}, got ${String(repo.url)}`)
    }
    if (repo.directory !== 'cli') {
      errors.push(`Expected repository.directory "cli", got ${String(repo.directory)}`)
    }
  }

  if (pkg.private === true) {
    errors.push('cli/package.json must not set private: true')
  }

  if (pkg.publishConfig?.access !== undefined && pkg.publishConfig.access !== 'public') {
    errors.push(`Expected publishConfig.access "public", got ${String(pkg.publishConfig.access)}`)
  }

  return { ok: errors.length === 0, errors }
}

/**
 * Evaluate git ancestry and existing GitHub Release overwrite protection rules.
 */
export function validateReleaseSourcePolicy({
  channel,
  isMainAncestor = null,
  existingRelease = null,
  eventName = 'local',
  dryRun = false,
}) {
  const errors = []
  const warnings = []

  if (isMainAncestor !== null) {
    if (channel === 'stable' && !isMainAncestor) {
      errors.push('Stable release commit must be an ancestor of origin/main')
    } else if (channel === 'beta' && isMainAncestor) {
      warnings.push('Beta release commit is already reachable from origin/main')
    }
  }

  if (existingRelease?.exists) {
    const tagLabel = existingRelease.tagName || 'target tag'
    if (existingRelease.isDraft === false) {
      if (eventName === 'push') {
        errors.push(
          `Public GitHub Release ${tagLabel} already exists; refusing tag push overwrite. Bump to a new patch version.`,
        )
      } else if (dryRun) {
        warnings.push(`Public GitHub Release ${tagLabel} already exists (dry-run rehearsal only).`)
      } else {
        warnings.push(
          `Public GitHub Release ${tagLabel} already exists; workflow_dispatch recovery will preserve GitHub assets.`,
        )
      }
    } else if (existingRelease.isDraft === true) {
      warnings.push(`Draft GitHub Release ${tagLabel} already exists; assets will be updated cleanly.`)
    }
  }

  return { ok: errors.length === 0, errors, warnings }
}

/**
 * Detect whether npm output or an Error represents HTTP 404 / version not found.
 */
export function isNpmNotFoundError(input) {
  if (!input) return false
  const text =
    typeof input === 'string'
      ? input
      : [input.message, input.stderr, input.stdout].filter(Boolean).join('\n')
  return /\bE404\b|404 Not Found|is not in this registry|No match found for version/i.test(text)
}

/**
 * Pure state machine deciding npm publish / dist-tag action for a candidate tarball.
 */
export function decideNpmPublish({ version, versionExists, integrityMatches, channelVersion }) {
  const target = parseCliVersion(version)
  if (!target) {
    return {
      action: 'reject',
      ok: false,
      reason: `Invalid target version: ${String(version)}`,
    }
  }

  let channelParsed = null
  if (channelVersion !== undefined && channelVersion !== null && String(channelVersion).trim() !== '') {
    channelParsed = parseCliVersion(String(channelVersion))
    if (!channelParsed) {
      return {
        action: 'reject',
        ok: false,
        reason: `Unrecognized registry dist-tag version: ${String(channelVersion)}`,
      }
    }
  }

  const cmpChannel = channelParsed ? compareCliVersions(target, channelParsed) : 1

  if (versionExists) {
    if (!integrityMatches) {
      return {
        action: 'reject',
        ok: false,
        reason: 'Published npm tarball integrity mismatches candidate artifact; bump a new patch version.',
      }
    }
    if (!channelParsed || cmpChannel > 0) {
      return {
        action: 'advance-tag',
        ok: true,
        reason: `Version ${target.version} already exists with matching integrity; advance ${target.npmDistTag} tag.`,
      }
    }
    return {
      action: 'verify',
      ok: true,
      reason: `Version ${target.version} already exists with matching integrity and ${target.npmDistTag} tag is up to date.`,
    }
  }

  if (channelParsed && cmpChannel <= 0) {
    return {
      action: 'reject',
      ok: false,
      reason: `Registry ${target.npmDistTag} tag already points to ${channelParsed.version} while ${target.version} is missing.`,
    }
  }

  return {
    action: 'publish',
    ok: true,
    reason: `Version ${target.version} is not published yet; publish candidate tarball under ${target.npmDistTag}.`,
  }
}

/**
 * Return true when a repo-relative path changes user-facing CLI behavior, packaging,
 * installers, or shipped skills/docs.
 */
export function isUserFacingCliPath(filePath) {
  if (typeof filePath !== 'string') return false
  const normalized = filePath.replaceAll('\\', '/').replace(/^\.\//, '')
  if (USER_FACING_FILES.has(normalized)) return true
  return USER_FACING_PREFIXES.some((prefix) => normalized.startsWith(prefix))
}

/**
 * Classify unreleased CLI commits into user-facing vs internal-only changes.
 */
export function classifyCliCommits(commits) {
  const userFacingCommits = []
  const internalOnlyCommits = []

  for (const commit of commits || []) {
    const files = Array.isArray(commit.files) ? commit.files : []
    const userFacingFiles = files.filter(isUserFacingCliPath)
    const entry = {
      sha: commit.sha,
      subject: commit.subject,
      files,
      userFacingFiles,
      kind: userFacingFiles.length > 0 ? 'user_facing' : 'internal_only',
    }
    if (entry.kind === 'user_facing') {
      userFacingCommits.push(entry)
    } else {
      internalOnlyCommits.push(entry)
    }
  }

  return {
    totalCommits: userFacingCommits.length + internalOnlyCommits.length,
    userFacingCommits,
    internalOnlyCommits,
  }
}

/**
 * Summarize unreleased CLI commits and live GitHub/npm channel parity into a single status.
 */
export function summarizeReleaseStatus({
  latestTag,
  packageVersion,
  commits = [],
  githubRelease = null,
  npmInfo = null,
  offline = false,
}) {
  const latestParsed = latestTag ? parseCliVersion(latestTag) : null
  const classified = classifyCliCommits(commits)
  const skewReasons = []
  let missingAssets = []

  if (!offline) {
    if (githubRelease?.error) {
      skewReasons.push('github_query_error')
    } else if (!githubRelease?.exists) {
      skewReasons.push('missing_github_release')
    } else {
      if (githubRelease.isDraft) skewReasons.push('github_release_is_draft')
      const present = new Set(Array.isArray(githubRelease.assetNames) ? githubRelease.assetNames : [])
      missingAssets = EXPECTED_RELEASE_ASSETS.filter((name) => !present.has(name))
      if (missingAssets.length > 0) skewReasons.push('missing_github_assets')
    }

    const expectedVersion = latestParsed?.version ?? packageVersion
    const npmLatest = npmInfo?.latest ?? null
    if (npmInfo?.error) {
      skewReasons.push('npm_query_error')
    } else if (!npmLatest) {
      skewReasons.push('missing_npm_latest')
    } else if (expectedVersion && npmLatest !== expectedVersion) {
      skewReasons.push('npm_version_mismatch')
    }
  }

  let status = 'up_to_date'
  let nextAction = 'No user-facing CLI changes or channel skew detected.'

  if (!offline && skewReasons.length > 0) {
    status = 'channel_skew'
    nextAction = `Resolve channel skew (${skewReasons.join(', ')}) before cutting a new release.`
  } else if (classified.userFacingCommits.length > 0) {
    status = 'release_recommended'
    nextAction =
      'Review unreleased user-facing commits, verify any dependent gateway API is live, update cli/CHANGELOG.md, bump cli/package.json, and trigger cli-release.yml (dry_run=true first).'
  } else if (classified.internalOnlyCommits.length > 0) {
    status = 'docs_or_tests_only'
    nextAction = 'Only internal docs/tests changed under cli/; ride along with the next functional or fix release.'
  }

  return {
    status,
    offline,
    latestTag: latestParsed?.tag ?? null,
    latestVersion: latestParsed?.version ?? null,
    packageVersion: packageVersion ?? null,
    unreleased: {
      totalCommits: classified.totalCommits,
      userFacingCount: classified.userFacingCommits.length,
      internalOnlyCount: classified.internalOnlyCommits.length,
      userFacingCommits: classified.userFacingCommits,
      internalOnlyCommits: classified.internalOnlyCommits,
    },
    channels: {
      github: githubRelease,
      npm: npmInfo,
      missingAssets,
      skewReasons,
    },
    nextAction,
  }
}

function runCommand(cmd, args, { cwd } = {}) {
  const res = spawnSync(cmd, args, {
    cwd,
    encoding: 'utf8',
    env: process.env,
  })
  const stderr = res.stderr || (res.error ? res.error.message : '')
  return {
    ok: res.status === 0 && !res.error,
    code: res.status ?? 1,
    stdout: res.stdout || '',
    stderr,
  }
}

function readJsonFileSafe(filePath) {
  if (!existsSync(filePath)) {
    return { ok: false, error: `Missing JSON file: ${filePath}` }
  }
  try {
    return { ok: true, data: JSON.parse(readFileSync(filePath, 'utf8')) }
  } catch (err) {
    return { ok: false, error: `Invalid JSON in ${filePath}: ${err.message}` }
  }
}

function resolveRepoRoot() {
  const res = runCommand('git', ['rev-parse', '--show-toplevel'])
  return res.ok ? res.stdout.trim() : process.cwd()
}

function checkInstallerMirror(repoRoot) {
  const errors = []
  const pairs = [
    ['cli/scripts/install.sh', 'web/public/install.sh'],
    ['cli/scripts/install.ps1', 'web/public/install.ps1'],
  ]
  for (const [srcRel, dstRel] of pairs) {
    const srcPath = join(repoRoot, srcRel)
    const dstPath = join(repoRoot, dstRel)
    if (!existsSync(srcPath)) {
      errors.push(`Missing installer script: ${srcRel}`)
      continue
    }
    if (!existsSync(dstPath)) {
      errors.push(`Missing web/public installer mirror: ${dstRel}`)
      continue
    }
    const srcBuf = readFileSync(srcPath)
    const dstBuf = readFileSync(dstPath)
    if (!srcBuf.equals(dstBuf)) {
      errors.push(`${dstRel} differs from ${srcRel}; run cp ${srcRel} ${dstRel}`)
    }
    if (srcRel.endsWith('install.sh')) {
      const shText = srcBuf.toString('utf8')
      if (!shText.includes(`OMNIMUX_RELEASE_REPO="${EXPECTED_RELEASE_REPO}"`)) {
        errors.push(`${srcRel} missing OMNIMUX_RELEASE_REPO="${EXPECTED_RELEASE_REPO}"`)
      }
    }
  }
  return errors
}

function fetchGithubRelease(tag, repoRoot) {
  const res = runCommand(
    'gh',
    ['release', 'view', tag, '--json', 'tagName,isDraft,isPrerelease,assets'],
    { cwd: repoRoot },
  )
  if (!res.ok) {
    const combined = `${res.stderr}\n${res.stdout}`
    if (/release not found|HTTP 404/i.test(combined)) {
      return { ok: true, release: { exists: false, tagName: tag, isDraft: null, assetNames: [] } }
    }
    return {
      ok: false,
      error: `Failed to query GitHub Release ${tag}: ${res.stderr.trim() || res.stdout.trim()}`,
    }
  }
  const parsed = JSON.parse(res.stdout)
  return {
    ok: true,
    release: {
      exists: true,
      tagName: parsed.tagName,
      isDraft: Boolean(parsed.isDraft),
      isPrerelease: Boolean(parsed.isPrerelease),
      assetNames: Array.isArray(parsed.assets) ? parsed.assets.map((a) => a.name) : [],
    },
  }
}

function fetchNpmDistTags(pkgName, repoRoot) {
  const res = runCommand('npm', ['view', pkgName, 'dist-tags', '--json'], { cwd: repoRoot })
  if (!res.ok) {
    const combined = `${res.stderr}\n${res.stdout}`
    if (isNpmNotFoundError(combined)) {
      return { ok: true, distTags: {} }
    }
    return {
      ok: false,
      error: `Failed to query npm dist-tags for ${pkgName}: ${res.stderr.trim() || res.stdout.trim()}`,
    }
  }
  const trimmed = res.stdout.trim()
  if (!trimmed) return { ok: true, distTags: {} }
  return { ok: true, distTags: JSON.parse(trimmed) }
}

function fetchNpmVersionIntegrity(pkgName, version, repoRoot) {
  const res = runCommand('npm', ['view', `${pkgName}@${version}`, 'dist.integrity', '--json'], {
    cwd: repoRoot,
  })
  if (!res.ok) {
    const combined = `${res.stderr}\n${res.stdout}`
    if (isNpmNotFoundError(combined)) {
      return { ok: true, exists: false, integrity: null }
    }
    return {
      ok: false,
      error: `Failed to query npm dist.integrity for ${pkgName}@${version}: ${res.stderr.trim() || res.stdout.trim()}`,
    }
  }
  const trimmed = res.stdout.trim()
  if (!trimmed) return { ok: true, exists: false, integrity: null }
  const integrity = JSON.parse(trimmed)
  return { ok: Boolean(integrity), exists: Boolean(integrity), integrity: integrity || null }
}

const BOOLEAN_FLAGS = new Set([
  'json',
  'offline',
  'check-main-ancestry',
  'skip-release-check',
  'help',
])

export function parseCliArgs(argv) {
  const positionals = []
  const flags = {}
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (!arg.startsWith('--')) {
      positionals.push(arg)
      continue
    }
    const eqIdx = arg.indexOf('=')
    if (eqIdx !== -1) {
      flags[arg.slice(2, eqIdx)] = arg.slice(eqIdx + 1)
      continue
    }
    const key = arg.slice(2)
    const next = argv[i + 1]
    if (!BOOLEAN_FLAGS.has(key) && next !== undefined && !next.startsWith('--')) {
      flags[key] = next
      i += 1
    } else {
      flags[key] = true
    }
  }
  return { positionals, flags }
}

function parseBooleanFlag(val, fallback = false) {
  if (val === undefined) return fallback
  if (typeof val === 'boolean') return val
  const norm = String(val).trim().toLowerCase()
  if (norm === 'true' || norm === '1' || norm === 'yes') return true
  if (norm === 'false' || norm === '0' || norm === 'no') return false
  return fallback
}

function handlePreflight(flags, repoRoot) {
  const pkgPath = resolve(repoRoot, String(flags['package-json'] || 'cli/package.json'))
  const changelogPath = resolve(repoRoot, String(flags.changelog || 'cli/CHANGELOG.md'))
  const pkgRes = readJsonFileSafe(pkgPath)
  const errors = []
  const warnings = []

  if (!pkgRes.ok) {
    errors.push(pkgRes.error)
    return {
      ok: false,
      version: null,
      tag: null,
      channel: null,
      npmDistTag: null,
      isPrerelease: false,
      sourceSha: null,
      existingRelease: null,
      warnings,
      errors,
    }
  }

  const pkg = pkgRes.data
  const targetRaw = flags.version ? String(flags.version) : pkg.version
  const parsed = parseCliVersion(targetRaw)

  if (!parsed) {
    errors.push(`Invalid CLI version "${targetRaw}". Expected X.Y.Z or X.Y.Z-beta.N.`)
  } else {
    const pkgCheck = validatePackageMetadata(pkg, parsed.version)
    errors.push(...pkgCheck.errors)

    if (!existsSync(changelogPath)) {
      errors.push(`Missing changelog file: ${changelogPath}`)
    } else {
      const changelogText = readFileSync(changelogPath, 'utf8')
      if (!hasChangelogSection(changelogText, parsed.version)) {
        errors.push(`cli/CHANGELOG.md is missing a non-empty "## ${parsed.version}" section`)
      }
    }
  }

  errors.push(...checkInstallerMirror(repoRoot))

  let isMainAncestor = null
  if (parseBooleanFlag(flags['check-main-ancestry'], false) && parsed) {
    const anc = runCommand('git', ['merge-base', '--is-ancestor', 'HEAD', 'origin/main'], {
      cwd: repoRoot,
    })
    if (anc.ok) {
      isMainAncestor = true
    } else if (anc.code === 1) {
      isMainAncestor = false
    } else {
      errors.push(`Unable to verify origin/main ancestry: ${anc.stderr.trim() || anc.stdout.trim()}`)
    }
  }

  let existingRelease = null
  if (!parseBooleanFlag(flags['skip-release-check'], false) && parsed) {
    const relRes = fetchGithubRelease(parsed.tag, repoRoot)
    if (!relRes.ok) {
      errors.push(relRes.error)
    } else {
      existingRelease = relRes.release
    }
  }

  if (parsed) {
    const policy = validateReleaseSourcePolicy({
      channel: parsed.channel,
      isMainAncestor,
      existingRelease,
      eventName: String(flags.event || 'local'),
      dryRun: parseBooleanFlag(flags['dry-run'], false),
    })
    errors.push(...policy.errors)
    warnings.push(...policy.warnings)
  }

  const headRes = runCommand('git', ['rev-parse', 'HEAD'], { cwd: repoRoot })
  const sourceSha = headRes.ok ? headRes.stdout.trim() : null

  return {
    ok: errors.length === 0,
    version: parsed?.version ?? null,
    tag: parsed?.tag ?? null,
    channel: parsed?.channel ?? null,
    npmDistTag: parsed?.npmDistTag ?? null,
    isPrerelease: parsed?.isPrerelease ?? false,
    sourceSha,
    existingRelease,
    warnings,
    errors,
  }
}

function handleNpmPolicy(flags, repoRoot) {
  const tgzPath = flags.tgz ? resolve(repoRoot, String(flags.tgz)) : ''
  const pkgName = String(flags.package || EXPECTED_PACKAGE_NAME)
  const parsed = parseCliVersion(flags.version ? String(flags.version) : '')

  if (!tgzPath || !existsSync(tgzPath)) {
    return { ok: false, action: 'reject', reason: `Tarball not found: ${tgzPath}` }
  }
  if (!parsed) {
    return { ok: false, action: 'reject', reason: `Invalid CLI version: ${String(flags.version)}` }
  }
  if (flags.channel && String(flags.channel) !== parsed.channel) {
    return {
      ok: false,
      action: 'reject',
      reason: `Version ${parsed.version} resolves to channel ${parsed.channel}, not ${flags.channel}`,
    }
  }

  const bytes = readFileSync(tgzPath)
  const localIntegrity = `sha512-${createHash('sha512').update(bytes).digest('base64')}`

  const verLookup = fetchNpmVersionIntegrity(pkgName, parsed.version, repoRoot)
  if (!verLookup.ok) {
    return { ok: false, action: 'reject', reason: verLookup.error }
  }

  const distTagLookup = fetchNpmDistTags(pkgName, repoRoot)
  if (!distTagLookup.ok) {
    return { ok: false, action: 'reject', reason: distTagLookup.error }
  }

  const channelVersion = distTagLookup.distTags?.[parsed.npmDistTag] ?? null
  const integrityMatches = verLookup.exists && verLookup.integrity === localIntegrity
  const decision = decideNpmPublish({
    version: parsed.version,
    versionExists: verLookup.exists,
    integrityMatches,
    channelVersion,
  })

  return {
    ...decision,
    package: pkgName,
    version: parsed.version,
    tag: parsed.tag,
    channel: parsed.channel,
    npmDistTag: parsed.npmDistTag,
    localIntegrity,
    remoteIntegrity: verLookup.integrity,
    versionExists: verLookup.exists,
    integrityMatches,
    channelVersion,
  }
}

function findLatestStableTag(repoRoot) {
  const res = runCommand('git', ['tag', '--list', 'cli-v*'], { cwd: repoRoot })
  if (!res.ok) return null
  const stableTags = res.stdout
    .split(/\r?\n/)
    .map((t) => parseCliVersion(t.trim()))
    .filter((p) => p && !p.isPrerelease)
    .sort((a, b) => compareCliVersions(b, a))
  return stableTags[0] ?? null
}

function readCliCommitsSince(latestTag, baseRef, repoRoot) {
  const range = latestTag ? `${latestTag}..${baseRef}` : baseRef
  const res = runCommand(
    'git',
    ['log', range, '--format=%x1e%H%x1f%s', '--name-only', '--', 'cli/'],
    { cwd: repoRoot },
  )
  if (!res.ok) {
    throw new Error(`git log failed for ${range}: ${res.stderr.trim() || res.stdout.trim()}`)
  }

  const commits = []
  for (const record of res.stdout.split('\x1e')) {
    const trimmed = record.trim()
    if (!trimmed) continue
    const lines = trimmed.split(/\r?\n/)
    const header = lines[0]
    const sep = header.indexOf('\x1f')
    if (sep === -1) continue
    const sha = header.slice(0, sep)
    const subject = header.slice(sep + 1)
    const files = lines
      .slice(1)
      .map((f) => f.trim())
      .filter(Boolean)
    commits.push({ sha, subject, files })
  }
  return commits
}

function handleStatus(flags, repoRoot) {
  const offline = parseBooleanFlag(flags.offline, false)
  let baseRef = flags['base-ref'] ? String(flags['base-ref']) : 'origin/main'
  const refCheck = runCommand('git', ['rev-parse', '--verify', baseRef], { cwd: repoRoot })
  if (!refCheck.ok) {
    baseRef = 'HEAD'
  }

  const pkgRes = readJsonFileSafe(join(repoRoot, 'cli/package.json'))
  if (!pkgRes.ok) {
    throw new Error(pkgRes.error)
  }
  const pkg = pkgRes.data
  const latest = findLatestStableTag(repoRoot)
  const commits = readCliCommitsSince(latest?.tag ?? null, baseRef, repoRoot)

  let githubRelease = null
  let npmInfo = null

  if (!offline && latest) {
    const relRes = fetchGithubRelease(latest.tag, repoRoot)
    githubRelease = relRes.ok
      ? relRes.release
      : { exists: false, error: relRes.error, tagName: latest.tag, isDraft: null, assetNames: [] }

    const npmRes = fetchNpmDistTags(EXPECTED_PACKAGE_NAME, repoRoot)
    npmInfo = npmRes.ok
      ? {
          package: EXPECTED_PACKAGE_NAME,
          latest: npmRes.distTags?.latest ?? null,
          beta: npmRes.distTags?.beta ?? null,
          distTags: npmRes.distTags,
        }
      : { package: EXPECTED_PACKAGE_NAME, latest: null, beta: null, error: npmRes.error }
  }

  return summarizeReleaseStatus({
    latestTag: latest?.tag ?? null,
    packageVersion: pkg.version,
    commits,
    githubRelease,
    npmInfo,
    offline,
  })
}

function printHumanStatus(result) {
  console.log(`CLI release status: ${result.status}`)
  console.log(`Latest stable tag:  ${result.latestTag ?? '(none)'}`)
  console.log(`cli/package.json:   ${result.packageVersion}`)
  console.log(
    `Unreleased commits: ${result.unreleased.totalCommits} total (${result.unreleased.userFacingCount} user-facing, ${result.unreleased.internalOnlyCount} internal-only)`,
  )
  for (const commit of result.unreleased.userFacingCommits) {
    console.log(`  [user-facing] ${commit.sha.slice(0, 8)} ${commit.subject} (${commit.userFacingFiles.join(', ')})`)
  }
  for (const commit of result.unreleased.internalOnlyCommits) {
    console.log(`  [internal]    ${commit.sha.slice(0, 8)} ${commit.subject}`)
  }
  if (!result.offline) {
    const ghSummary = result.channels.github?.error
      ? `query error (${result.channels.github.error})`
      : result.channels.github?.exists
        ? `${result.channels.github.isDraft ? 'draft' : 'published'} (${result.channels.github.assetNames?.length ?? 0}/7 assets)`
        : 'missing'
    const npmSummary = result.channels.npm?.error
      ? `query error (${result.channels.npm.error})`
      : `latest=${result.channels.npm?.latest ?? '(missing)'}`
    console.log(`GitHub Release:     ${ghSummary}`)
    console.log(`npm dist-tag:       ${npmSummary}`)
    if (result.channels.skewReasons.length > 0) {
      console.log(`Skew reasons:       ${result.channels.skewReasons.join(', ')}`)
    }
  } else {
    console.log('Channel checks:     skipped (--offline)')
  }
  console.log(`Next action:        ${result.nextAction}`)
}

function printHumanPreflight(result) {
  console.log(`CLI preflight: ${result.ok ? 'PASS' : 'FAIL'} (${result.tag ?? 'unknown'}, channel=${result.channel ?? 'unknown'})`)
  for (const warn of result.warnings) console.log(`WARN: ${warn}`)
  for (const err of result.errors) console.error(`ERROR: ${err}`)
}

function printHumanNpmPolicy(result) {
  console.log(`npm policy: action=${result.action} (${result.reason})`)
}

export function main(argv = process.argv.slice(2)) {
  const { positionals, flags } = parseCliArgs(argv)
  const subcommand = positionals[0]
  const asJson = parseBooleanFlag(flags.json, false)
  const repoRoot = resolveRepoRoot()

  if (!subcommand || subcommand === '--help' || subcommand === '-h') {
    console.error('Usage: node scripts/ops/cli-release-guard.mjs <preflight|npm-policy|status> [flags]')
    return subcommand ? 0 : 2
  }

  let result
  if (subcommand === 'preflight') {
    result = handlePreflight(flags, repoRoot)
  } else if (subcommand === 'npm-policy') {
    result = handleNpmPolicy(flags, repoRoot)
  } else if (subcommand === 'status') {
    result = handleStatus(flags, repoRoot)
  } else {
    console.error(`Unknown subcommand: ${subcommand}`)
    return 2
  }

  if (asJson) {
    console.log(JSON.stringify(result, null, 2))
  } else if (subcommand === 'preflight') {
    printHumanPreflight(result)
  } else if (subcommand === 'npm-policy') {
    printHumanNpmPolicy(result)
  } else {
    printHumanStatus(result)
  }

  if (subcommand === 'preflight' || subcommand === 'npm-policy') {
    return result.ok ? 0 : 1
  }
  return 0
}

function isMainModule() {
  if (!process.argv[1]) return false
  try {
    return pathToFileURL(realpathSync(process.argv[1])).href === import.meta.url
  } catch {
    return resolve(process.argv[1]) === fileURLToPath(import.meta.url)
  }
}

if (isMainModule()) {
  process.exit(main())
}
