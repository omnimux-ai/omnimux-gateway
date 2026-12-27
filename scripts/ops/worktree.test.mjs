import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

const SOURCE_WORKTREE_SH = fileURLToPath(new URL('./worktree.sh', import.meta.url))

function git(cwd, ...args) {
  return execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
}

function createMockGh(binDir, prMapPath) {
  const ghPath = join(binDir, 'mock-gh')
  writeFileSync(
    ghPath,
    `#!/usr/bin/env node
const { readFileSync } = require('node:fs');
const args = process.argv.slice(2);
if (args[0] !== 'pr' || args[1] !== 'view') {
  process.stderr.write('unexpected gh command: ' + args.join(' ') + '\\n');
  process.exit(2);
}
const num = String(args[2]);
const map = JSON.parse(readFileSync(${JSON.stringify(prMapPath)}, 'utf8'));
const pr = map[num];
if (!pr) {
  process.stderr.write('PR not found: ' + num + '\\n');
  process.exit(1);
}
process.stdout.write([pr.state, pr.headRefName, pr.headRefOid, pr.baseRefName, pr.mergeCommit || ''].join('\\t') + '\\n');
`,
  )
  chmodSync(ghPath, 0o755)
  return ghPath
}

function setupRepo() {
  const root = mkdtempSync(join(tmpdir(), 'omnimux-worktree-sh-test-'))
  const bare = join(root, 'origin.git')
  const primary = join(root, 'repo')
  const prMapPath = join(root, 'prs.json')

  execFileSync('git', ['init', '--bare', bare], { encoding: 'utf8' })
  execFileSync('git', ['clone', bare, primary], { encoding: 'utf8' })
  git(primary, 'config', 'user.name', 'Test User')
  git(primary, 'config', 'user.email', 'test@example.com')
  git(primary, 'checkout', '-b', 'main')
  mkdirSync(join(primary, 'scripts/ops'), { recursive: true })
  writeFileSync(join(primary, 'scripts/ops/worktree.sh'), readFileSync(SOURCE_WORKTREE_SH, 'utf8'))
  chmodSync(join(primary, 'scripts/ops/worktree.sh'), 0o755)
  writeFileSync(join(primary, 'README.md'), 'base\n')
  writeFileSync(join(primary, 'NOTE.md'), 'move me\n')
  git(primary, 'add', 'README.md', 'NOTE.md', 'scripts/ops/worktree.sh')
  git(primary, 'commit', '-m', 'init')
  git(primary, 'push', '-u', 'origin', 'main')
  writeFileSync(prMapPath, JSON.stringify({}))
  const ghBin = createMockGh(root, prMapPath)
  return { root, bare, primary, prMapPath, ghBin }
}

function runWt(primary, ghBin, args, cwd = primary) {
  return spawnSync('/bin/bash', [join(primary, 'scripts/ops/worktree.sh'), ...args], {
    cwd,
    encoding: 'utf8',
    env: { ...process.env, OMNIMUX_GH_BIN: ghBin },
  })
}

test('new --type fix creates fix/<task>, audit reports status, and ship refuses missing --pr or unmerged PR', () => {
  const { root, primary, prMapPath, ghBin } = setupRepo()
  try {
    const mk = runWt(primary, ghBin, ['new', 'repair-rule', '--type', 'fix'])
    assert.equal(mk.status, 0, mk.stderr)
    const wt = join(primary, '.worktrees/repair-rule')
    assert.equal(git(wt, 'symbolic-ref', '--short', 'HEAD'), 'fix/repair-rule')

    writeFileSync(join(wt, 'README.md'), 'base\nfixed\n')
    git(wt, 'add', 'README.md')
    git(wt, 'commit', '-m', 'fix: readme')
    const headSha = git(wt, 'rev-parse', 'HEAD')

    const auditRes = runWt(primary, ghBin, ['audit'])
    assert.equal(auditRes.status, 0, auditRes.stderr)
    assert.match(auditRes.stdout, /fix\/repair-rule/)
    assert.match(auditRes.stdout, /unmerged/)

    const missingPr = runWt(primary, ghBin, ['ship', 'repair-rule'])
    assert.notEqual(missingPr.status, 0)
    assert.match(missingPr.stderr, /requires --pr/)

    writeFileSync(
      prMapPath,
      JSON.stringify({
        42: { state: 'OPEN', headRefName: 'fix/repair-rule', headRefOid: headSha, baseRefName: 'main', mergeCommit: '' },
      }),
    )
    const openPr = runWt(primary, ghBin, ['ship', 'repair-rule', '--pr', '42'])
    assert.notEqual(openPr.status, 0)
    assert.match(openPr.stderr, /expected MERGED/)

    writeFileSync(
      prMapPath,
      JSON.stringify({
        43: {
          state: 'MERGED',
          headRefName: 'fix/repair-rule',
          headRefOid: '0'.repeat(40),
          baseRefName: 'main',
          mergeCommit: '1'.repeat(40),
        },
      }),
    )
    const mismatchedRemove = runWt(primary, ghBin, ['remove', 'repair-rule', '--pr', '43'])
    assert.notEqual(mismatchedRemove.status, 0)
    assert.match(mismatchedRemove.stderr, /differs from local worktree HEAD/)

    const missingTaskFlag = runWt(primary, ghBin, ['rescue-primary', '--task'])
    assert.notEqual(missingTaskFlag.status, 0)
    assert.match(missingTaskFlag.stderr, /--task requires a value/)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('ship --pr verifies MERGED PR, syncs main, keeps or cleans worktree, and clean handles fix/* branches', () => {
  const { root, bare, primary, prMapPath, ghBin } = setupRepo()
  try {
    assert.equal(runWt(primary, ghBin, ['new', 'ship-demo', '--type', 'fix']).status, 0)
    const wt = join(primary, '.worktrees/ship-demo')
    writeFileSync(join(wt, 'README.md'), 'base\nshipped\n')
    git(wt, 'add', 'README.md')
    git(wt, 'commit', '-m', 'fix: shipped change')
    git(wt, 'push', '-u', 'origin', 'fix/ship-demo')
    const headSha = git(wt, 'rev-parse', 'HEAD')

    // Simulate Merge Queue merging fix/ship-demo into origin/main from another clone.
    const merger = join(root, 'merger')
    execFileSync('git', ['clone', bare, merger], { encoding: 'utf8' })
    git(merger, 'config', 'user.name', 'Merger Bot')
    git(merger, 'config', 'user.email', 'merger@example.com')
    git(merger, 'checkout', 'main')
    git(merger, 'merge', '--no-ff', 'origin/fix/ship-demo', '-m', 'Merge pull request #77')
    git(merger, 'push', 'origin', 'main')
    const mergeSha = git(merger, 'rev-parse', 'HEAD')

    writeFileSync(
      prMapPath,
      JSON.stringify({
        77: {
          state: 'MERGED',
          headRefName: 'fix/ship-demo',
          headRefOid: headSha,
          baseRefName: 'main',
          mergeCommit: mergeSha,
        },
      }),
    )

    // First ship with --keep-worktree preserves worktree and syncs primary main.
    const kept = runWt(primary, ghBin, ['ship', 'ship-demo', '--pr', '77', '--keep-worktree'])
    assert.equal(kept.status, 0, kept.stderr)
    assert.equal(existsSync(wt), true)
    assert.equal(git(primary, 'rev-parse', 'HEAD'), mergeSha)

    // Second ship without --keep-worktree cleans worktree and fix/* branch.
    const cleaned = runWt(primary, ghBin, ['ship', 'ship-demo', '--pr', '77'])
    assert.equal(cleaned.status, 0, cleaned.stderr)
    assert.equal(existsSync(wt), false)
    const branches = git(primary, 'branch', '--list', 'fix/ship-demo')
    assert.equal(branches, '')

    // Create a second fix/* worktree already merged in origin/main and verify `clean` removes it.
    assert.equal(runWt(primary, ghBin, ['new', 'merged-fix', '--type', 'fix']).status, 0)
    const cleanRes = runWt(primary, ghBin, ['clean'])
    assert.equal(cleanRes.status, 0, cleanRes.stderr)
    assert.equal(existsSync(join(primary, '.worktrees/merged-fix')), false)
    assert.equal(git(primary, 'branch', '--list', 'fix/merged-fix'), '')
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('rescue-primary atomically moves tracked and untracked dirty files into a chore/* worktree and syncs main', () => {
  const { root, bare, primary, ghBin } = setupRepo()
  try {
    // Advance origin/main remotely while primary has dirty tracked + untracked edits.
    const updater = join(root, 'updater')
    execFileSync('git', ['clone', bare, updater], { encoding: 'utf8' })
    git(updater, 'config', 'user.name', 'Remote Updater')
    git(updater, 'config', 'user.email', 'updater@example.com')
    git(updater, 'checkout', 'main')
    writeFileSync(join(updater, 'CHANGELOG.md'), 'remote update\n')
    git(updater, 'add', 'CHANGELOG.md')
    git(updater, 'commit', '-m', 'docs: changelog')
    git(updater, 'push', 'origin', 'main')
    const remoteMainSha = git(updater, 'rev-parse', 'HEAD')

    writeFileSync(join(primary, 'README.md'), 'base\nlocal dirty tracked\n')
    git(primary, 'mv', 'NOTE.md', 'NOTE-moved.md')
    mkdirSync(join(primary, 'nested'), { recursive: true })
    writeFileSync(join(primary, 'nested/notes.txt'), 'untracked content\n')

    const rescued = runWt(primary, ghBin, ['rescue-primary', '--task', 'rescue-test'])
    assert.equal(rescued.status, 0, rescued.stderr)
    assert.match(rescued.stdout, /RESCUE_BRANCH=chore\/rescue-test/)
    assert.match(rescued.stdout, new RegExp(`PRIMARY_HEAD=${remoteMainSha}`))

    assert.equal(git(primary, 'status', '--porcelain', '--', '.', ':!.worktrees'), '')
    assert.equal(git(primary, 'rev-parse', 'HEAD'), remoteMainSha)

    const rescueWt = join(primary, '.worktrees/rescue-test')
    assert.equal(readFileSync(join(rescueWt, 'README.md'), 'utf8'), 'base\nlocal dirty tracked\n')
    assert.equal(existsSync(join(rescueWt, 'NOTE.md')), false)
    assert.equal(readFileSync(join(rescueWt, 'NOTE-moved.md'), 'utf8'), 'move me\n')
    assert.equal(readFileSync(join(rescueWt, 'nested/notes.txt'), 'utf8'), 'untracked content\n')
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('new auto-sweeps clean merged-branch worktrees and syncs primary main while preserving fresh and unmerged worktrees', () => {
  const { root, bare, primary, ghBin } = setupRepo()
  try {
    // 1. A task merged via a --no-ff merge commit (non-first parent on origin/main)
    assert.equal(runWt(primary, ghBin, ['new', 'merged-task', '--type', 'fix']).status, 0)
    const mergedWt = join(primary, '.worktrees/merged-task')
    writeFileSync(join(mergedWt, 'README.md'), 'base\nmerged\n')
    git(mergedWt, 'add', 'README.md')
    git(mergedWt, 'commit', '-m', 'fix: merged task')
    git(mergedWt, 'push', '-u', 'origin', 'fix/merged-task')

    const merger = join(root, 'merger')
    execFileSync('git', ['clone', bare, merger], { encoding: 'utf8' })
    git(merger, 'config', 'user.name', 'Merger Bot')
    git(merger, 'config', 'user.email', 'merger@example.com')
    git(merger, 'checkout', 'main')
    git(merger, 'merge', '--no-ff', 'origin/fix/merged-task', '-m', 'Merge pull request #90')
    git(merger, 'push', 'origin', 'main')
    const remoteMainSha = git(merger, 'rev-parse', 'HEAD')

    // 2. A fresh uncommitted worktree sitting directly at an older mainline commit
    assert.equal(runWt(primary, ghBin, ['new', 'fresh-idle', '--type', 'feat', '--no-sweep']).status, 0)
    const freshWt = join(primary, '.worktrees/fresh-idle')

    // 3. A dirty unmerged worktree
    assert.equal(runWt(primary, ghBin, ['new', 'dirty-wip', '--type', 'fix', '--no-sweep']).status, 0)
    const dirtyWt = join(primary, '.worktrees/dirty-wip')
    writeFileSync(join(dirtyWt, 'WIP.md'), 'work in progress\n')

    // Running `new` for the next task sweeps only `merged-task` and fast-forwards primary main.
    const nextRes = runWt(primary, ghBin, ['new', 'next-task', '--type', 'feat'])
    assert.equal(nextRes.status, 0, nextRes.stderr)
    assert.equal(existsSync(mergedWt), false)
    assert.equal(git(primary, 'branch', '--list', 'fix/merged-task'), '')
    assert.equal(git(primary, 'rev-parse', 'HEAD'), remoteMainSha)
    assert.equal(existsSync(freshWt), true)
    assert.equal(existsSync(dirtyWt), true)
    assert.equal(existsSync(join(primary, '.worktrees/next-task')), true)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})
