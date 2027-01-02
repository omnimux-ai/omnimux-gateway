import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'
import {
  ReviewPacketError,
  analyzeReviewRisks,
  buildPacket,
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

test('analyzeReviewRisks stays quiet for new test files and highlights gate and weakening signals', () => {
  const cleanRisks = analyzeReviewRisks({
    files: [
      ['M', 'service/foo.go'],
      ['A', 'service/foo_test.go'],
    ],
    diff: [
      'diff --git a/service/foo.go b/service/foo.go',
      '@@ -1,2 +1,2 @@',
      '-return 1',
      '+return 2',
      'diff --git a/service/foo_test.go b/service/foo_test.go',
      '@@ -0,0 +1,4 @@',
      '+func TestFoo(t *testing.T) {',
      '+  assert.Equal(t, 2, Foo())',
      '+}',
    ].join('\n'),
  })
  assert.equal(cleanRisks.hasHighRisk, false)

  const cleanPacket = buildPacket({
    state: {
      branch: 'feat/clean',
      base: 'origin/main',
      baseSha: 'a'.repeat(40),
      baseDate: '2027-01-01T00:00:00Z',
      mergeBase: 'a'.repeat(40),
      headSha: 'b'.repeat(40),
      files: [['M', 'service/foo.go'], ['A', 'service/foo_test.go']],
      diff: 'diff --git a/service/foo.go b/service/foo.go\n@@ -1 +1 @@\n-a\n+b\n',
    },
    taskInputs: [{ title: '需求输入', name: 'req.md', text: 'ok' }],
    evidence: [{ name: 'ev.txt', text: 'ok' }],
    generatedAt: '2027-01-02',
  })
  assert.ok(cleanPacket.includes('未命中门禁文件变动、既有断言删改、新增跳过或检查屏蔽信号。'))

  const lintDisable = ['eslint', 'disable'].join('-')
  const tsIgnore = ['@ts', 'ignore'].join('-')
  const risky = analyzeReviewRisks({
    files: [
      ['M', '.github/workflows/ci.yml'],
      ['M', 'scripts/ops/check-spec-hygiene.mjs'],
      ['M', 'scripts/ops/required-pr-checks.mjs'],
      ['M', '.gitleaks.toml'],
      ['M', 'service/bar_test.go'],
      ['M', 'web/src/routeTree.gen.ts'],
      ['M', 'web/src/generated.ts'],
      ['M', 'web/src/app.ts'],
      ['M', 'scripts/ops/fixture_test.mjs'],
      ['D', 'service/old_test.go'],
    ],
    fileContents: new Map([
      ['web/src/generated.ts', `// Code generated by tool. DO NOT EDIT.\n// ${tsIgnore}\n`],
    ]),
    diff: [
      'diff --git a/service/bar_test.go b/service/bar_test.go',
      '@@ -10,1 +10,2 @@',
      '-assert.Equal(t, 42, got)',
      '+assert.NotNil(t, got)',
      '+t.Skip("temporary")',
      'diff --git a/web/src/routeTree.gen.ts b/web/src/routeTree.gen.ts',
      '@@ -1,0 +1,1 @@',
      '+/* ' + lintDisable + ' */',
      'diff --git a/web/src/generated.ts b/web/src/generated.ts',
      '@@ -1,0 +1,1 @@',
      '+// ' + tsIgnore,
      'diff --git a/web/src/app.ts b/web/src/app.ts',
      '@@ -1,0 +1,2 @@',
      '+// docs mention # noqa here',
      '+// ' + tsIgnore,
      'diff --git a/scripts/ops/fixture_test.mjs b/scripts/ops/fixture_test.mjs',
      '@@ -1,0 +1,1 @@',
      `+const sample = '+t.Skip("temporary")'`,
    ].join('\n'),
  })
  assert.equal(risky.hasHighRisk, true)
  assert.deepEqual(risky.gateFiles, [
    '.github/workflows/ci.yml',
    'scripts/ops/check-spec-hygiene.mjs',
    'scripts/ops/required-pr-checks.mjs',
    '.gitleaks.toml',
  ])
  assert.deepEqual(risky.deletedTestFiles, ['service/old_test.go'])
  assert.deepEqual(risky.removedAssertionsByFile, [{ file: 'service/bar_test.go', count: 1 }])
  assert.equal(risky.suspectedWeakenings.length, 1)
  assert.equal(risky.addedSkips.length, 1)
  assert.deepEqual(risky.addedSkips.map((x) => x.file), ['service/bar_test.go'])
  assert.deepEqual(risky.addedSuppressions.map((x) => x.file), ['web/src/app.ts'])
  assert.equal(risky.addedSuppressions.length, 1)

  const riskyPacket = buildPacket({
    state: {
      branch: 'chore/gate',
      base: 'origin/main',
      baseSha: 'a'.repeat(40),
      baseDate: '2027-01-01T00:00:00Z',
      mergeBase: 'a'.repeat(40),
      headSha: 'c'.repeat(40),
      files: [['M', '.github/workflows/ci.yml'], ['M', 'service/bar_test.go']],
      diff: [
        'diff --git a/service/bar_test.go b/service/bar_test.go',
        '@@ -10,1 +10,1 @@',
        '-assert.Equal(t, 42, got)',
        '+assert.NotNil(t, got)',
      ].join('\n'),
    },
    taskInputs: [{ title: '需求输入', name: 'req.md', text: 'ok' }],
    evidence: [{ name: 'ev.txt', text: 'ok' }],
    generatedAt: '2027-01-02',
  })
  assert.ok(riskyPacket.includes('**[门禁与工作流变动]**'))
  assert.ok(riskyPacket.includes('**[疑似强断言转弱断言]**'))
})
