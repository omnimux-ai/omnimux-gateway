import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import {
  checkRatchetCeilings,
  findBareSkipsInDiff,
  findEmptyTests,
  findUnreasonedSuppressionsInDiff,
  runHygieneCheck,
} from './check-test-hygiene.mjs'

const SKIP_CALL = ['t.', 'Skip'].join('')
const SKIP_NOW_CALL = ['t.', 'SkipNow'].join('')
const IT_SKIP = ['it.', 'skip'].join('')
const DESC_SKIP_IF = ['describe.', 'skipIf'].join('')
const PY_UNI_SKIP = ['@unittest.', 'skip'].join('')
const NOLINT = ['//', 'nolint'].join('')
const ESLINT_DISABLE = ['eslint', 'disable'].join('-')
const OXLINT_DISABLE_NEXT = ['oxlint', 'disable-next-line'].join('-')
const TS_IGNORE = ['@ts', 'ignore'].join('-')
const TS_NOCHECK = ['@ts', 'nocheck'].join('-')
const PY_NOQA = ['# ', 'noqa'].join('')
const PY_TYPE_IGNORE = ['# type: ', 'ignore'].join('')

test('findEmptyTests catches empty Go, JS/TS, and Python test bodies without flagging valid patterns', () => {
  const goEmpty = 'package x\nfunc TestBlank(t *testing.T) {\n\t// only comment\n}\n'
  assert.equal(findEmptyTests('pkg/x_test.go', goEmpty).length, 1)

  const goValid = 'package x\nfunc TestGood(t *testing.T) {\n\tassert.Equal(t, 1, 1)\n}\n'
  assert.equal(findEmptyTests('pkg/x_test.go', goValid).length, 0)

  const jsEmpty = "test('empty', () => {\n  /* nothing yet */\n})\n"
  assert.equal(findEmptyTests('web/src/a.test.ts', jsEmpty).length, 1)

  // PR #433 parameterized test.each and PR #492 consolidated stronger assertion both pass
  const jsParam = [
    "test.each([['en', 'Workspace'], ['zh', '工作台']])('nav %s', async (lng, label) => {",
    '  expect(label).toBeTruthy()',
    '})',
    "it('keeps order', () => {",
    '  expect(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()',
    '})',
  ].join('\n')
  assert.equal(findEmptyTests('web/src/nav.test.tsx', jsParam).length, 0)

  const pyEmpty = 'def test_empty(self):\n    """doc only"""\n    pass\n'
  assert.equal(findEmptyTests('services/foo/test_foo.py', pyEmpty).length, 1)

  const pyValid = 'def test_real(self):\n    self.assertEqual(1, 1)\n'
  assert.equal(findEmptyTests('services/foo/test_foo.py', pyValid).length, 0)
})

test('findBareSkipsInDiff blocks bare skips and allows reasoned skips or skipIf', () => {
  assert.equal(
    findBareSkipsInDiff([{ file: 'a_test.go', line: 5, text: `\t${SKIP_CALL}()` }]).length,
    1,
  )
  assert.equal(
    findBareSkipsInDiff([{ file: 'a_test.go', line: 5, text: `\t${SKIP_NOW_CALL}()` }]).length,
    1,
  )
  // PR #489 pattern: conditional skip with explicit reason string passes
  assert.equal(
    findBareSkipsInDiff([{ file: 'service/audio_input_probe_test.go', line: 12, text: `\t${SKIP_CALL}("ffprobe not installed")` }]).length,
    0,
  )

  assert.equal(
    findBareSkipsInDiff([{ file: 'web/src/a.test.ts', line: 3, text: `${IT_SKIP}('flaky', () => {})` }]).length,
    1,
  )
  const reasonedJs = new Map([['web/src/a.test.ts', "// waiting on fixture update\n" + `${IT_SKIP}('x', () => {})\n`]])
  assert.equal(
    findBareSkipsInDiff([{ file: 'web/src/a.test.ts', line: 2, text: `${IT_SKIP}('x', () => {})` }], reasonedJs).length,
    0,
  )
  assert.equal(
    findBareSkipsInDiff([{ file: 'web/src/a.test.ts', line: 4, text: `${DESC_SKIP_IF}(!existsSync(dir))('suite', () => {})` }]).length,
    0,
  )

  assert.equal(
    findBareSkipsInDiff([{ file: 'services/x/test_x.py', line: 2, text: `${PY_UNI_SKIP}()` }]).length,
    1,
  )
  assert.equal(
    findBareSkipsInDiff([{ file: 'services/x/test_x.py', line: 2, text: `${PY_UNI_SKIP}("requires GPU runtime")` }]).length,
    0,
  )
})

test('findUnreasonedSuppressionsInDiff blocks bare suppressions and ignores generated files or string literals', () => {
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'pkg/a.go', line: 10, text: `x() ${NOLINT}` }]).length,
    1,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'pkg/a.go', line: 10, text: `x() ${NOLINT}:errcheck` }]).length,
    1,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'pkg/a.go', line: 10, text: `x() ${NOLINT}:errcheck // best-effort cleanup` }]).length,
    0,
  )

  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: `/* ${ESLINT_DISABLE} */` }]).length,
    1,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: `// ${OXLINT_DISABLE_NEXT} no-explicit-any -- vendor payload` }]).length,
    0,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: `// ${TS_IGNORE}` }]).length,
    1,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: `// ${TS_NOCHECK}` }]).length,
    1,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: `// ${TS_IGNORE} upstream type mismatch` }]).length,
    0,
  )
  // Generated route tree is ignored
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/routeTree.gen.ts', line: 1, text: `// ${TS_NOCHECK}` }]).length,
    0,
  )
  // String literal containing directive text is ignored
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: `const re = "${NOLINT}"` }]).length,
    0,
  )
  // Valid non-trivial regex literal should not trigger false positives
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: 'const re = /\\/\\/\\s*nolint\\b/' }]).length,
    0,
  )

  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'services/x/a.py', line: 1, text: `import foo  ${PY_NOQA}` }]).length,
    1,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'services/x/a.py', line: 1, text: `import foo  ${PY_NOQA}: E402` }]).length,
    0,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'services/x/a.py', line: 1, text: `x = 1  ${PY_TYPE_IGNORE}` }]).length,
    1,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'services/x/a.py', line: 1, text: `x = 1  ${PY_TYPE_IGNORE}[arg-type]` }]).length,
    0,
  )
})

test('checkRatchetCeilings blocks loosened ceilings and untagged baseline additions', () => {
  const baseSpec = 'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 1,\n  privateTermsSpecs: 2,\n})\n'
  const tighterSpec = 'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 0,\n  privateTermsSpecs: 2,\n})\n'
  const looserSpec = 'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 2,\n  privateTermsSpecs: 2,\n})\n'

  assert.equal(checkRatchetCeilings({ baseSpecText: baseSpec, targetSpecText: tighterSpec }).length, 0)
  assert.equal(checkRatchetCeilings({ baseSpecText: baseSpec, targetSpecText: looserSpec }).length, 1)

  const baseGo = JSON.stringify({ entries: [{ source: 'model/a.go', target: 'service/b', origin: 'fork-debt' }] })
  const tighterGo = JSON.stringify({ entries: [] })
  const badAddGo = JSON.stringify({
    entries: [
      { source: 'model/a.go', target: 'service/b', origin: 'fork-debt' },
      { source: 'model/c.go', target: 'service/d', origin: 'fork-debt' },
    ],
  })
  const validUpstreamSyncGo = JSON.stringify({
    entries: [
      { source: 'model/a.go', target: 'service/b', origin: 'fork-debt' },
      {
        source: 'model/c.go',
        target: 'relay/common',
        origin: 'upstream-sync',
        upstreamSyncCommit: '69b6fd004',
        reason: 'synced from upstream release',
      },
    ],
  })

  assert.equal(checkRatchetCeilings({ baseGoBaselineText: baseGo, targetGoBaselineText: tighterGo }).length, 0)
  assert.equal(checkRatchetCeilings({ baseGoBaselineText: baseGo, targetGoBaselineText: badAddGo }).length, 1)
  assert.equal(checkRatchetCeilings({ baseGoBaselineText: baseGo, targetGoBaselineText: validUpstreamSyncGo }).length, 0)
})

test('runHygieneCheck works across --staged and --base/--head in a real git repo', () => {
  const dir = mkdtempSync(join(tmpdir(), 'omnimux-hygiene-test-'))
  const git = (...args) => execFileSync('git', args, { cwd: dir, encoding: 'utf8' }).trim()
  try {
    git('init', '-b', 'main')
    git('config', 'user.name', 'Test')
    git('config', 'user.email', 'test@example.com')
    mkdirSync(join(dir, 'pkg'), { recursive: true })
    writeFileSync(join(dir, 'pkg/a_test.go'), 'package pkg\nfunc TestInit(t *testing.T) {\n\tif false { t.Fatal("x") }\n}\n')
    git('add', '.')
    git('commit', '-m', 'init')
    const baseSha = git('rev-parse', 'HEAD')

    writeFileSync(
      join(dir, 'pkg/b_test.go'),
      `package pkg\nfunc TestBad(t *testing.T) {\n}\n`,
    )
    git('add', 'pkg/b_test.go')
    const stagedBad = runHygieneCheck({ cwd: dir, staged: true })
    assert.equal(stagedBad.violations.length, 1)
    assert.equal(stagedBad.violations[0].rule, 'empty_test_body')

    writeFileSync(
      join(dir, 'pkg/b_test.go'),
      `package pkg\nfunc TestGood(t *testing.T) {\n\t${SKIP_CALL}("requires external service")\n}\n`,
    )
    git('add', 'pkg/b_test.go')
    assert.equal(runHygieneCheck({ cwd: dir, staged: true }).violations.length, 0)
    git('commit', '-m', 'add valid test')
    const headSha = git('rev-parse', 'HEAD')
    assert.equal(runHygieneCheck({ cwd: dir, base: baseSha, head: headSha }).violations.length, 0)
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
