import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'
import {
  ReviewPacketError,
  createReviewPacket,
  fenceFor,
  findSecrets,
  sanitizeBranch,
} from './review-packet.mjs'

function git(cwd, ...args) {
  return execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
}

function setupWorktreeFixture() {
  const root = mkdtempSync(join(tmpdir(), 'omnimux-review-packet-test-'))
  const bare = join(root, 'origin.git')
  const primary = join(root, 'primary')
  const wt = join(primary, '.worktrees', 'sample-task')
  const outDir = join(root, 'out')

  execFileSync('git', ['init', '--bare', bare], { encoding: 'utf8' })
  execFileSync('git', ['clone', bare, primary], { encoding: 'utf8' })
  git(primary, 'config', 'user.name', 'Test Author')
  git(primary, 'config', 'user.email', 'test@example.com')
  git(primary, 'checkout', '-b', 'main')
  writeFileSync(join(primary, 'README.md'), 'initial\n')
  git(primary, 'add', 'README.md')
  git(primary, 'commit', '-m', 'init')
  git(primary, 'push', '-u', 'origin', 'main')

  mkdirSync(join(primary, '.worktrees'), { recursive: true })
  git(primary, 'worktree', 'add', '-b', 'feat/sample-task', wt, 'origin/main')
  writeFileSync(join(wt, 'README.md'), 'initial\nchanged line\n```\ninside code\n```\n')
  git(wt, 'add', 'README.md')
  git(wt, 'commit', '-m', 'feat: update readme')
  const headSha = git(wt, 'rev-parse', 'HEAD')

  return { root, primary, wt, outDir, headSha }
}

test('creates clean 0600 review packet with SHA headers and dynamic fences', () => {
  const { root, wt, outDir, headSha } = setupWorktreeFixture()
  try {
    const reqPath = join(root, 'request.md')
    const prPath = join(root, 'pr.md')
    const evPath = join(root, 'evidence.txt')
    writeFileSync(reqPath, '请完成自动化合入脚本\n')
    writeFileSync(prPath, '## Change\n\n更新脚本\n')
    writeFileSync(evPath, `head=${headSha}\nnode --test -> pass 1\n`)

    const packetPath = createReviewPacket({
      cwd: wt,
      request: reqPath,
      prBody: prPath,
      evidence: [evPath],
      outDir,
      now: new Date('2026-12-01T00:00:00Z'),
    })

    const mode = statSync(packetPath).mode & 0o777
    assert.equal(mode, 0o600)
    const content = readFileSync(packetPath, 'utf8')
    assert.match(content, new RegExp(`- head: \`${headSha}\``))
    assert.match(content, /## 需求与 PR 输入/)
    assert.match(content, /## 改动（diff）/)
    assert.match(content, /## 测试证据（原文）/)
    assert.match(content, /````diff/)
    assert.ok(content.includes('verdict: PASS'))
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('rejects dirty working tree, stale evidence, binary input, and in-repo outDir', () => {
  const { root, primary, wt, outDir, headSha } = setupWorktreeFixture()
  try {
    const reqPath = join(root, 'request.md')
    const evPath = join(root, 'evidence.txt')
    const staleEvPath = join(root, 'stale.txt')
    const binPath = join(root, 'shot.png')
    writeFileSync(reqPath, '任务需求\n')
    writeFileSync(evPath, `commit ${headSha.slice(0, 7)} passed\n`)
    writeFileSync(staleEvPath, 'commit deadbeef passed\n')
    writeFileSync(binPath, Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x00]))

    assert.throws(
      () => createReviewPacket({ cwd: wt, request: reqPath, evidence: [staleEvPath], outDir }),
      (err) => err instanceof ReviewPacketError && /未绑定当前 head/.test(err.message),
    )

    assert.throws(
      () => createReviewPacket({ cwd: wt, request: reqPath, evidence: [binPath], outDir }),
      (err) => err instanceof ReviewPacketError && /不是 UTF-8 文本/.test(err.message),
    )

    assert.throws(
      () => createReviewPacket({ cwd: wt, request: reqPath, evidence: [evPath], outDir: join(wt, 'packets') }),
      (err) => err instanceof ReviewPacketError && /不能位于仓库内/.test(err.message),
    )

    assert.throws(
      () => createReviewPacket({ cwd: wt, request: reqPath, evidence: [evPath], outDir: join(primary, 'packets') }),
      (err) => err instanceof ReviewPacketError && /不能位于仓库内/.test(err.message),
    )

    writeFileSync(join(wt, 'dirty.txt'), 'uncommitted\n')
    assert.throws(
      () => createReviewPacket({ cwd: wt, request: reqPath, evidence: [evPath], outDir }),
      (err) => err instanceof ReviewPacketError && /未提交或未忽略改动/.test(err.message),
    )
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('blocks secrets and public-boundary violations without echoing matched secret values', () => {
  const { root, wt, outDir, headSha } = setupWorktreeFixture()
  try {
    const fakeGhToken = ['ghp', 'a'.repeat(36)].join('_')
    const fakeOpenAiKey = ['sk', 'proj', 'b'.repeat(24)].join('-')
    const hostUserPath = ['', 'Users', 'operator', 'repo'].join('/')
    const reqPath = join(root, 'request.md')
    const evPath = join(root, 'evidence.txt')
    writeFileSync(reqPath, `配置 ${SUPPLIER_TERMS[0]} 路径 ${hostUserPath}\n`)
    writeFileSync(evPath, `head=${headSha}\ntoken=${fakeGhToken}\n`)

    let caught = null
    try {
      createReviewPacket({ cwd: wt, request: reqPath, evidence: [evPath], outDir })
    } catch (error) {
      caught = error
    }
    assert.ok(caught instanceof ReviewPacketError)
    assert.equal(caught.message.includes(fakeGhToken), false)
    assert.match(caught.message, /疑似GitHub token/)
    assert.match(caught.message, /疑似包含本机用户目录路径/)
    assert.match(caught.message, /疑似包含渠道供应商名称/)

    const hits = findSecrets([{ name: 'sample', text: `key=${fakeOpenAiKey}\npath=.reports/run.json` }])
    assert.equal(hits.length, 2)
    assert.equal(hits.join('\n').includes(fakeOpenAiKey), false)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('fenceFor and sanitizeBranch handle edge cases', () => {
  assert.equal(fenceFor('plain'), '```')
  assert.equal(fenceFor('````nested````'), '`````')
  assert.equal(sanitizeBranch('feat/a/b'), 'feat-a-b')
  assert.equal(sanitizeBranch('HEAD'), 'HEAD')
})
