import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { checkRepoPublicBoundary, inspectPublicBoundaryPath, inspectPublicBoundaryText } from './check-public-boundary.mjs'

test('allows clean source and synthetic test paths', () => {
  const fakeHome = ['', 'Users', 'example', 'notes.md'].join('/')
  assert.deepEqual(inspectPublicBoundaryText('docs/guide.md', `Use path ${fakeHome} with CSC_NAME env var.`), [])
})

test('blocks private ops refs, real home paths, Apple signing identities, Keychain names, and margin terms', () => {
  const privateRepo = ['omnimux', 'ops'].join('-')
  const realHome = ['', 'Users', 'operator1', 'repo', 'file.txt'].join('/')
  const signing = `Developer ID Application: Sample Dev (${['ABC', '1234567'].join('')})`
  const kc = ['omnimux', 'production', 'admin_password'].join('/')
  const margin = '30% approved ' + 'margin'
  const internalDir = ['.agent-reports', 'run.json'].join('/')

  assert.equal(inspectPublicBoundaryText('README.md', privateRepo).length, 1)
  assert.equal(inspectPublicBoundaryText('README.md', realHome).length, 1)
  assert.equal(inspectPublicBoundaryText('electron/package.json', signing).length, 1)
  assert.equal(inspectPublicBoundaryText('docs/setup.md', kc).length, 1)
  assert.equal(inspectPublicBoundaryText('docs/pricing.md', margin).length, 1)
  assert.equal(inspectPublicBoundaryText('docs/note.md', internalDir).length, 1)
})

test('staged mode scans staged index entries', () => {
  const dir = mkdtempSync(join(tmpdir(), 'gw-boundary-'))
  try {
    execFileSync('git', ['init'], { cwd: dir, stdio: 'ignore' })
    const bad = join(dir, 'sample.txt')
    writeFileSync(bad, ['', 'Volumes', 'nas', 'cold', 'backups', 'agent', ''].join('/'))
    execFileSync('git', ['add', 'sample.txt'], { cwd: dir, stdio: 'ignore' })
    const res = checkRepoPublicBoundary({ root: dir, staged: true })
    assert.equal(res.ok, false)
    assert.ok(res.findings.some((f) => f.includes('sample.txt')))
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('inspectPublicBoundaryPath blocks local control and plaintext secret filenames while allowing templates', () => {
  const blocked = [
    'AGENTS.local.md',
    'sub/CLAUDE.local.md',
    'GEMINI.md',
    'local.agents.md',
    '.agents/hooks.json',
    '.agents/skills/ops-boundary/SKILL.md',
    '.dsh/hooks.local.json',
    '.env',
    '.env.local',
    'deploy/.env.production',
    'certs/server.pem',
    'keys/dev.key',
    'credentials.json',
    'service-account-prod.json',
    'scripts/ops/.secrets.local.json',
  ]
  for (const file of blocked) {
    assert.equal(inspectPublicBoundaryPath(file).length > 0, true, `expected ${file} to be blocked`)
  }

  const allowed = [
    '.env.example',
    'deploy/.env.example',
    'prod.env.example',
    'AGENTS.md',
    'CLAUDE.md',
    '.agents/rules/fork-hard-gates.md',
  ]
  for (const file of allowed) {
    assert.deepEqual(inspectPublicBoundaryPath(file), [], `expected ${file} to be allowed`)
  }
})

test('staged mode blocks forbidden filenames even when contents are empty', () => {
  const dir = mkdtempSync(join(tmpdir(), 'gw-boundary-paths-'))
  try {
    execFileSync('git', ['init'], { cwd: dir, stdio: 'ignore' })
    writeFileSync(join(dir, 'AGENTS.local.md'), '')
    writeFileSync(join(dir, '.env'), '')
    execFileSync('git', ['add', '-f', 'AGENTS.local.md', '.env'], { cwd: dir, stdio: 'ignore' })
    const res = checkRepoPublicBoundary({ root: dir, staged: true })
    assert.equal(res.ok, false)
    assert.ok(res.findings.some((f) => f.includes('AGENTS.local.md')))
    assert.ok(res.findings.some((f) => f.includes('.env')))
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('scans large binary paths and guard sources in the index and working tree without echoing matches', () => {
  const dir = mkdtempSync(join(tmpdir(), 'gw-artifacts-'))
  try {
    execFileSync('git', ['init'], { cwd: dir, stdio: 'ignore' })
    const home = ['', 'Users', 'operator42', 'project', 'main.go'].join('/')
    const repo = ['omnimux', 'ops'].join('-')
    const guard = 'scripts/ops/check-pr-body.mjs'
    mkdirSync(join(dir, 'scripts/ops'), { recursive: true })
    writeFileSync(join(dir, guard), repo)
    writeFileSync(join(dir, 'app'), Buffer.concat([Buffer.alloc(5 * 1024 * 1024), Buffer.from(home)]))
    execFileSync('git', ['add', '.'], { cwd: dir })
    for (const staged of [false, true]) {
      const { findings } = checkRepoPublicBoundary({ root: dir, staged })
      assert.ok(findings.some(f => f.startsWith('app:')))
      assert.ok(findings.some(f => f.startsWith(guard)))
      assert.ok(findings.every(f => !f.includes(home) && !f.includes(repo)))
    }
    writeFileSync(join(dir, guard), '')
    const windowsHome = ['C:', 'Users', 'Sample Operator', 'main.go'].join('\\')
    writeFileSync(join(dir, 'app'), '\0' + windowsHome)
    const windows = checkRepoPublicBoundary({ root: dir })
    assert.ok(windows.findings.some(f => f.includes('embedded home path') && !f.includes(windowsHome)))
    const margin = '30% approved ' + 'margin'
    const service = ['omnimux', 'production', 'sample_service'].join('/')
    writeFileSync(join(dir, 'app'), ' '.repeat(5 * 1024 * 1024) + margin + '\n' + service + '\0')
    const late = checkRepoPublicBoundary({ root: dir })
    assert.ok(late.findings.some(f => f.includes('commercial margin')))
    assert.ok(late.findings.some(f => f.includes('Keychain')))
    assert.ok(late.findings.every(f => !f.includes(margin) && !f.includes(service)))
    writeFileSync(join(dir, 'app'), Buffer.from([0, 1, 2]))
    assert.equal(checkRepoPublicBoundary({ root: dir }).ok, true)
    assert.equal(checkRepoPublicBoundary({ root: dir, staged: true }).ok, false)
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('release, container and desktop Go builds strip local paths', () => {
  for (const file of ['Dockerfile', 'Dockerfile.dev', 'electron/build.sh', '.github/workflows/release.yml',
    '.github/workflows/electron-build.yml', 'services/inspiration/Makefile']) {
    const source = readFileSync(new URL('../../' + file, import.meta.url), 'utf8')
    const commands = source.split('\n').filter(line => !line.trimStart().startsWith('#') && /\bgo\s+build\s/.test(line))
    assert.ok(commands.length, file)
    for (const command of commands) assert.match(command, /\bgo\s+build\s+.*?-trimpath(?:\s|$)/, file)
  }
})

test('unreadable staged content blocks publication without child process diagnostics', () => {
  const dir = mkdtempSync(join(tmpdir(), 'gw-index-'))
  try {
    const git = (...args) => execFileSync('git', args, { cwd: dir, stdio: 'ignore' })
    git('init', '--object-format=sha1')
    git('update-index', '--add', '--cacheinfo', '100644,' + '1'.repeat(40) + ',sample')
    const result = checkRepoPublicBoundary({ root: dir, staged: true })
    assert.equal(result.ok, false)
    assert.deepEqual(result.findings, ['Cannot inspect staged content. Check index entries and the 128 MiB scan limit.'])
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
