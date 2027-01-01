#!/usr/bin/env node
/**
 * Public-repository boundary gate for omnimux-gateway.
 *
 * Scans tracked files (default) or staged additions/modifications (`--staged`)
 * for leaked private-ops references, real operator home paths, hardcoded
 * Apple Developer signing identities / Team IDs, production Keychain service
 * names, and commercial margin / upstream cost notes.
 *
 * Usage:
 *   node scripts/ops/check-public-boundary.mjs [--staged] [--root <dir>]
 */
import { execFileSync } from 'node:child_process'
import { existsSync, lstatSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const SELF_EXEMPT_FILES = new Set([
  'scripts/ops/check-public-boundary.mjs',
  'scripts/ops/check-public-boundary.test.mjs',
  'scripts/ops/check-pr-body.mjs',
  'scripts/ops/check-pr-body.test.mjs',
  'scripts/ops/guard-public-boundary.mjs',
  'scripts/ops/guard-public-boundary.test.mjs',
])

const LOCAL_CONTROL_FILE_PATTERNS = [
  /(?:^|\/)(?:AGENTS\.local\.md|CLAUDE\.local\.md|GEMINI\.md|local\.agents\.md)$/i,
  /^\.agents\/hooks\.json$/i,
  /^\.agents\/skills\/ops-boundary(?:\/|$)/i,
  /^\.dsh(?:\/|$)/i,
]

const ENV_EXAMPLE_RE = /(?:^|\/)(?:[^/]*\.)?env\.example$/i

const SECRET_FILE_PATTERNS = [
  /(?:^|\/)\.env(?:\.[^/]+)?$/i,
  /\.(?:pem|key|p12|pfx)$/i,
  /(?:^|\/)(?:id_rsa(?:\.[^/]+)?|credentials\.json|service-account[^/]*\.json|\.secrets\.local\.json)$/i,
]

export const PRIVATE_REPO_INFRA_RE =
  /omnimux[-_](?:infra|operations|ops)|railway-verify=[0-9a-f]{32,}|\/Volumes\/[^/\s]+\/[^/\s]+\/backups\//i

const HOME_PATH_RE =
  /(?<![\w./\\-])(?:file:\/\/)?(?:\/(?:Users|home)\/|[A-Za-z]:[\\/]+Users[\\/]+)([A-Za-z0-9_][\w.@%+\-]*)(?=[\\/'\"\s)]|$)/g

const SYNTHETIC_HOME_USERS = new Set([
  'alice',
  'demo',
  'dev',
  'dsh',
  'example',
  'local',
  'me',
  'omnimux',
  'runner',
  'someone',
  'test',
  'tester',
  'user',
  'yourname',
  'yourusername',
])

const APPLE_SIGNING_RE =
  /Developer ID Application:\s*[^\n"']*?\([A-Z0-9]{10}\)|CSC_NAME\s*[:=]\s*['"][^$'"]+\([A-Z0-9]{10}\)/

const KEYCHAIN_SERVICE_RE =
  /omnimux\/(?:production|staging)\/[A-Za-z0-9_.-]+|cloudflare\/omnimux-[A-Za-z0-9_.-]+|omnimux-cloudflare-[A-Za-z0-9_.-]+/

const COMMERCIAL_COST_RE =
  /\b\d+%\s*(?:approved\s+)?margin\b|margin\s+pricing|毛利率?\s*[:：]?\s*\d+%|上游参考成本|上游成本\s*[:：=]?\s*[$¥￥]?\s*\d+|采购底价|(?<![A-Za-z0-9_.-])\.agent-reports\//i

function git(root, args) {
  return execFileSync('git', ['--no-optional-locks', ...args], {
    cwd: root,
    encoding: 'utf8',
    maxBuffer: 64 * 1024 * 1024,
    env: { ...process.env, GIT_OPTIONAL_LOCKS: '0' },
  })
}

export function inspectPublicBoundaryPath(relPath) {
  const normalized = String(relPath || '')
    .replace(/\\/g, '/')
    .replace(/^\.\//, '')
    .replace(/^\/+/, '')
  if (!normalized || SELF_EXEMPT_FILES.has(normalized)) return []

  const findings = []
  if (LOCAL_CONTROL_FILE_PATTERNS.some((re) => re.test(normalized))) {
    findings.push(`${normalized}: forbidden local agent/host control file`)
  }
  if (!ENV_EXAMPLE_RE.test(normalized) && SECRET_FILE_PATTERNS.some((re) => re.test(normalized))) {
    findings.push(`${normalized}: forbidden plaintext secret/env/key file`)
  }
  return findings
}

export function inspectPublicBoundaryText(relPath, content) {
  if (SELF_EXEMPT_FILES.has(relPath)) {
    return PRIVATE_REPO_INFRA_RE.test(content) ? [`${relPath}: private ops/infra reference`] : []
  }
  const findings = []
  const lines = String(content || '').split('\n')

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]
    const loc = `${relPath}:${i + 1}`

    const infraMatch = line.match(PRIVATE_REPO_INFRA_RE)
    if (infraMatch) {
      findings.push(`${loc}: private ops/infra reference`)
    }

    HOME_PATH_RE.lastIndex = 0
    for (const match of line.matchAll(HOME_PATH_RE)) {
      const user = match[1].toLowerCase()
      if (!SYNTHETIC_HOME_USERS.has(user)) {
        findings.push(`${loc}: operator home path`)
      }
    }

    if (APPLE_SIGNING_RE.test(line)) {
      findings.push(`${loc}: hardcoded Apple Developer signing identity / Team ID`)
    }

    const kcMatch = line.match(KEYCHAIN_SERVICE_RE)
    if (kcMatch) {
      findings.push(`${loc}: production Keychain service name (${kcMatch[0]})`)
    }

    const costMatch = line.match(COMMERCIAL_COST_RE)
    if (costMatch && !(relPath === '.gitignore' && costMatch[0] === '.agent-reports/')) {
      findings.push(`${loc}: commercial margin / upstream cost / internal report path (${costMatch[0]})`)
    }
  }

  return findings
}

export function checkRepoPublicBoundary({ root = process.cwd(), staged = false } = {}) {
  const repoRoot = resolve(root)
  const findings = []

  const filesRaw = staged
    ? git(repoRoot, ['diff', '--cached', '--diff-filter=ACMR', '--name-only', '-z'])
    : git(repoRoot, ['ls-files', '-z'])
  const files = filesRaw.split('\0').filter(Boolean)

  for (const relPath of files) {
    findings.push(...inspectPublicBoundaryPath(relPath))
    let raw
    if (staged) {
      try {
        raw = execFileSync('git', ['--no-optional-locks', 'cat-file', 'blob', `:${relPath}`], {
          cwd: repoRoot,
          maxBuffer: 128 * 1024 * 1024,
          stdio: ['ignore', 'pipe', 'ignore'],
        })
      } catch {
        // Child process errors may include the buffered contents of the staged file.
        findings.push('Cannot inspect staged content. Check index entries and the 128 MiB scan limit.')
        continue
      }
    } else {
      const fullPath = resolve(repoRoot, relPath)
      if (!existsSync(fullPath)) continue
      const st = lstatSync(fullPath)
      if (st.isSymbolicLink() || !st.isFile()) continue
      raw = readFileSync(fullPath)
    }

    if (raw.includes(0)) {
      // Debug paths can follow arbitrary bytes, including another printable string.
      const bytes = raw.toString('latin1')
      if (/(?:\/(?:Users|home)\/|[A-Za-z]:[\\/]+Users[\\/]+)[^\\/\s\x00]+[\\/]/i.test(bytes)) {
        findings.push(`${relPath}: embedded home path in binary`)
      }
      if (PRIVATE_REPO_INFRA_RE.test(bytes)) {
        findings.push(`${relPath}: private ops/infra reference in binary`)
      }
      // Preserve text checks for files with a NUL only after the original detection window.
      if (raw.subarray(0, 4096).includes(0)) continue
    }
    findings.push(...inspectPublicBoundaryText(relPath, raw.toString('utf8')))
  }

  return { ok: findings.length === 0, findings }
}

function main(argv) {
  const staged = argv.includes('--staged')
  const rootIdx = argv.indexOf('--root')
  const root = rootIdx !== -1 && argv[rootIdx + 1] ? argv[rootIdx + 1] : process.cwd()
  const res = checkRepoPublicBoundary({ root, staged })
  if (!res.ok) {
    console.error(`public-boundary gate: FAIL (${res.findings.length} violation(s))`)
    for (const f of res.findings) console.error(`  FAIL ${f}`)
    return 1
  }
  console.log(`public-boundary gate: OK (${staged ? 'staged' : 'tracked'})`)
  return 0
}

if (process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url))) {
  process.exit(main(process.argv.slice(2)))
}
