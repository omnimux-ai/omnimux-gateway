import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { checkRepoPublicBoundary, inspectPublicBoundaryText } from './check-public-boundary.mjs'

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
    writeFileSync(bad, 'Backup: /Volumes/nas/cold/backups/agent/\n')
    execFileSync('git', ['add', 'sample.txt'], { cwd: dir, stdio: 'ignore' })
    const res = checkRepoPublicBoundary({ root: dir, staged: true })
    assert.equal(res.ok, false)
    assert.ok(res.findings.some((f) => f.includes('sample.txt')))
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
