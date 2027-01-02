#!/usr/bin/env node
/**
 * scripts/ops/ci-scope.mjs
 *
 * Fail-closed path-based CI scope classifier for omnimux-gateway.
 * Emits six independent boolean flags (`backend`, `frontend`, `cli`,
 * `cli_installer`, `model_contract`, `python_services`) plus a compact `reason` string.
 *
 * Any unrecognized path, missing commit, empty diff, or non-PR/merge_group
 * event enables all six scopes so required gates never skip unsafely.
 */

import { spawnSync } from 'node:child_process'
import { appendFileSync, existsSync, readdirSync, readFileSync, realpathSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const FULL_SHA = /^[a-f0-9]{40}$/i
const DEFAULT_REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '../..')

const ALL_SCOPES = ['backend', 'frontend', 'cli', 'cli_installer', 'model_contract', 'python_services']

const PYTHON_SERVICE_PREFIXES = ['services/motion-depth/', 'services/motion-face-lock/']

const FULL_SUITE_EXACT = new Set([
  '.github/workflows/ci.yml',
  'scripts/ops/ci-scope.mjs',
  'scripts/ops/ci-scope.test.mjs',
  'makefile',
  'Makefile',
  'Dockerfile',
  'Dockerfile.dev',
  '.env.example',
  'VERSION',
  '.gitleaks.toml',
])

const CLI_INSTALLER_FROM_CLI = new Set(['cli/scripts/install.sh', 'cli/scripts/install.ps1'])
const CLI_INSTALLER_FROM_WEB = new Set(['web/public/install.sh', 'web/public/install.ps1'])

const BACKEND_EXACT = new Set([
  'main.go',
  'go.mod',
  'go.sum',
  '.agents/rules/lessons.md',
  '.agents/rules/fork-hard-gates.md',
])

const BACKEND_PREFIXES = [
  'common/',
  'constant/',
  'controller/',
  'dto/',
  'e2e/',
  'i18n/',
  'logger/',
  'mcpserver/',
  'middleware/',
  'model/',
  'oauth/',
  'oauth2as/',
  'pkg/',
  'plugins/',
  'relay/',
  'relaykit/',
  'router/',
  'service/',
  'services/',
  'setting/',
  'tokenkit/',
  'types/',
  'scripts/ops/',
]

const DOCS_NON_CI_EXACT = new Set([
  'AGENTS.md',
  'CLAUDE.md',
  'DESIGN.md',
  'README.md',
  'README.zh_CN.md',
  'LICENSE',
  'NOTICE',
  'THIRD-PARTY-LICENSES.md',
  '.gitignore',
  '.gitattributes',
  '.dockerignore',
  '.github/dependabot.yml',
  'docker-compose.yml',
  'docker-compose.dev.yml',
  'railway.toml',
  'new-api.service',
])

const DOCS_NON_CI_PREFIXES = [
  '.agents/',
  'docs/',
  '.github/workflows/',
  '.github/ISSUE_TEMPLATE/',
  '.github/PULL_REQUEST_TEMPLATE',
  'electron/',
  'deploy/',
  'supabase/',
  'assets/',
  '.githooks/',
]

function normalizePath(rawPath) {
  let normalized = String(rawPath || '').trim().replaceAll('\\', '/')
  while (normalized.startsWith('./')) normalized = normalized.slice(2)
  return normalized
}

function enableAll(result, reason) {
  for (const key of ALL_SCOPES) result[key] = true
  result.reasons.push(reason)
}

function hasPrefix(file, prefixes) {
  return prefixes.some((prefix) => file.startsWith(prefix))
}

function isSpecScript(file) {
  return file.startsWith('scripts/ops/check-spec-') && file.endsWith('.mjs')
}

export function loadSpecRepoPaths(repoRoot = DEFAULT_REPO_ROOT) {
  const specsDir = join(repoRoot, 'docs/model-governance/specs')
  const paths = new Set()
  if (!existsSync(specsDir)) return paths
  let entries
  try {
    entries = readdirSync(specsDir)
  } catch {
    return null
  }
  for (const name of entries) {
    if (!name.endsWith('.json')) continue
    let spec
    try {
      spec = JSON.parse(readFileSync(join(specsDir, name), 'utf8'))
    } catch {
      return null
    }
    const sources = Array.isArray(spec?.sources) ? spec.sources : []
    for (const src of sources) {
      const url = String(src?.url || '')
      if (!url.startsWith('repo:')) continue
      const target = normalizePath(url.slice('repo:'.length).split('#')[0])
      if (target) paths.add(target)
    }
  }
  return paths
}

export function classifyChangedFiles(files, options = {}) {
  const result = {
    backend: false,
    frontend: false,
    cli: false,
    cli_installer: false,
    model_contract: false,
    python_services: false,
    reasons: [],
  }
  const seenReasons = new Set()
  const addReason = (tag) => {
    if (!seenReasons.has(tag)) {
      seenReasons.add(tag)
      result.reasons.push(tag)
    }
  }

  if (!Array.isArray(files) || files.length === 0) {
    enableAll(result, 'empty-diff')
    return result
  }

  const specRepoPaths =
    options.specRepoPaths !== undefined
      ? options.specRepoPaths
      : loadSpecRepoPaths(options.repoRoot || DEFAULT_REPO_ROOT)
  if (specRepoPaths === null) {
    enableAll(result, 'spec-repo-paths-unavailable')
    return result
  }

  for (const rawFile of files) {
    const file = normalizePath(rawFile)
    if (!file) {
      enableAll(result, 'empty-path')
      return result
    }

    // Check repo: citations dynamically so check-spec-hygiene never skips on
    // edits or deletions of cited source files (including docs/openapi/relay.json).
    if (specRepoPaths.has(file)) {
      result.model_contract = true
      addReason('spec-repo-source')
    }

    // 1. Full-suite triggers
    if (FULL_SUITE_EXACT.has(file)) {
      for (const key of ALL_SCOPES) result[key] = true
      addReason(`full:${file}`)
      continue
    }

    // 2. Model contracts (cross-cutting: modelcontracts + Go router + web parity tests)
    if (file.startsWith('modelcontracts/') || file.startsWith('docs/model-governance/') || isSpecScript(file)) {
      result.model_contract = true
      result.backend = true
      result.frontend = true
      addReason('model-contract')
      continue
    }
    if (file === 'scripts/ops/check-supplier-names.mjs') {
      result.model_contract = true
      result.backend = true
      addReason('supplier-terms-script')
      continue
    }

    // 3. CLI installer parity
    if (CLI_INSTALLER_FROM_CLI.has(file)) {
      result.cli_installer = true
      result.cli = true
      result.backend = true
      addReason('cli-installer-cli')
      continue
    }
    if (CLI_INSTALLER_FROM_WEB.has(file)) {
      result.cli_installer = true
      result.frontend = true
      result.backend = true
      addReason('cli-installer-web')
      continue
    }

    // 4. CLI (controller/influencer_cli_e2e_test.go executes ../cli/src/bin.js)
    if (file.startsWith('cli/')) {
      result.cli = true
      result.backend = true
      addReason('cli')
      continue
    }
    if (file.startsWith('scripts/ops/cli-release-guard')) {
      result.cli = true
      result.backend = true
      addReason('cli-release-guard')
      continue
    }

    // 5. Cross-cutting web <-> backend files
    if (file.startsWith('web/public/')) {
      result.frontend = true
      result.backend = true
      addReason('web-public-cross')
      continue
    }
    if (
      file.startsWith('web/src/features/influencer/data/') ||
      file === 'web/src/features/influencer/lib/motion-visual-styles.ts'
    ) {
      result.frontend = true
      result.backend = true
      addReason('influencer-data-cross')
      continue
    }
    if (file === 'router/umami-before-send.js') {
      result.backend = true
      result.frontend = true
      addReason('umami-before-send-cross')
      continue
    }
    if (file.startsWith('relay/channel/')) {
      result.backend = true
      result.frontend = true
      addReason('relay-channel-models-cross')
      continue
    }
    if (file.startsWith('pkg/billingexpr/')) {
      result.backend = true
      result.frontend = true
      addReason('billingexpr-cross')
      continue
    }
    if (file.startsWith('service/influencer/data/')) {
      result.backend = true
      result.frontend = true
      addReason('influencer-taxonomy-cross')
      continue
    }
    if (file.startsWith('docs/product/')) {
      result.frontend = true
      addReason('docs-product-frontend')
      continue
    }

    // 6. Pure frontend
    if (file.startsWith('web/') || file === 'scripts/ops/frontend-ci.py') {
      result.frontend = true
      addReason('frontend')
      continue
    }

    // 6b. Single-file Python sidecar services (do not trigger full Go backend suite)
    if (hasPrefix(file, PYTHON_SERVICE_PREFIXES)) {
      result.python_services = true
      addReason('python-services')
      continue
    }

    // 7. Pure backend / ops scripts
    if (BACKEND_EXACT.has(file) || hasPrefix(file, BACKEND_PREFIXES)) {
      result.backend = true
      addReason('backend')
      continue
    }

    // 8. Docs / non-CI surfaces (unconditional supplier-name-gate still runs)
    if (DOCS_NON_CI_EXACT.has(file) || hasPrefix(file, DOCS_NON_CI_PREFIXES)) {
      addReason('docs-only')
      continue
    }

    // 9. Fail-closed fallback for any unknown/unclassified file
    for (const key of ALL_SCOPES) result[key] = true
    addReason(`unclassified:${file}`)
  }

  return result
}

function parseArgs(argv) {
  const options = {
    githubOutput: '',
    event: process.env.EVENT_NAME || process.env.GITHUB_EVENT_NAME || '',
    base: '',
    head: '',
  }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    const next = () => {
      if (argv[i + 1] === undefined) throw new Error(`missing value for ${arg}`)
      i += 1
      return argv[i]
    }
    if (arg === '--github-output') options.githubOutput = next()
    else if (arg === '--event') options.event = next()
    else if (arg === '--base') options.base = next()
    else if (arg === '--head') options.head = next()
    else throw new Error(`unknown argument: ${arg}`)
  }
  return options
}

function ensureCommitAvailable(sha, run) {
  const check = run('git', ['cat-file', '-e', `${sha}^{commit}`], { encoding: 'utf8', timeout: 30_000 })
  if (check.status === 0) return true
  const fetched = run('git', ['fetch', '--no-tags', '--depth=1', 'origin', sha], { encoding: 'utf8', timeout: 60_000 })
  if (fetched.status !== 0) return false
  return run('git', ['cat-file', '-e', `${sha}^{commit}`], { encoding: 'utf8', timeout: 30_000 }).status === 0
}

export function resolveCiScope(options = {}, deps = {}) {
  const run = deps.run || spawnSync
  const env = deps.env || process.env
  const event = options.event || env.EVENT_NAME || env.GITHUB_EVENT_NAME || ''

  const allTrue = (reason) => ({
    backend: true,
    frontend: true,
    cli: true,
    cli_installer: true,
    model_contract: true,
    python_services: true,
    reasons: [reason],
  })

  if (event !== 'pull_request' && event !== 'merge_group') {
    return allTrue(`event:${event || 'unknown'}`)
  }

  const base =
    options.base || (event === 'pull_request' ? env.PR_BASE_SHA : env.MG_BASE_SHA) || ''
  const head =
    options.head || (event === 'pull_request' ? env.PR_HEAD_SHA : env.MG_HEAD_SHA) || ''

  if (!FULL_SHA.test(base) || !FULL_SHA.test(head)) {
    return allTrue('git-diff-unavailable')
  }
  if (base.toLowerCase() === head.toLowerCase()) {
    return allTrue('empty-diff')
  }
  if (!ensureCommitAvailable(base, run) || !ensureCommitAvailable(head, run)) {
    return allTrue('git-diff-unavailable')
  }

  const range = event === 'pull_request' ? `${base}...${head}` : `${base}..${head}`
  const diff = run('git', ['diff', '--name-only', '--no-renames', range], {
    encoding: 'utf8',
    timeout: 60_000,
    maxBuffer: 16 * 1024 * 1024,
  })
  if (diff.error || diff.status !== 0) {
    return allTrue('git-diff-unavailable')
  }

  const files = String(diff.stdout || '')
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
  return classifyChangedFiles(files)
}

export function main(argv = process.argv.slice(2), deps = {}) {
  let options
  try {
    options = parseArgs(argv)
  } catch (error) {
    process.stderr.write(`[ci-scope] ${error.message}\n`)
    return 2
  }
  const scope = resolveCiScope(options, deps)
  const reason = scope.reasons.join(',') || 'none'
  const summary = {
    backend: scope.backend,
    frontend: scope.frontend,
    cli: scope.cli,
    cli_installer: scope.cli_installer,
    model_contract: scope.model_contract,
    python_services: scope.python_services,
    reason,
  }
  if (options.githubOutput) {
    const lines = ALL_SCOPES.map((key) => `${key}=${scope[key] ? 'true' : 'false'}`)
    lines.push(`reason=${reason}`)
    appendFileSync(options.githubOutput, `${lines.join('\n')}\n`, 'utf8')
  }
  process.stdout.write(`${JSON.stringify(summary, null, 2)}\n`)
  return 0
}

if (
  process.argv[1] &&
  existsSync(process.argv[1]) &&
  realpathSync(process.argv[1]) === realpathSync(fileURLToPath(import.meta.url))
) {
  process.exitCode = main()
}
