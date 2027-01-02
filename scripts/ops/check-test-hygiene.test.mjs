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
  parseUnifiedDiffAddedLines,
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
  // Skip markers inside string literals (e.g. test assertions about skip syntax) do not false-positive
  assert.equal(
    findBareSkipsInDiff([{ file: 'pkg/a_test.go', line: 4, text: `\tassert.Contains(t, src, "${SKIP_CALL}()")` }]).length,
    0,
  )
  assert.equal(
    findBareSkipsInDiff([{ file: 'services/x/test_a.py', line: 2, text: '    assert "pytest.' + 'skip()" in src' }]).length,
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
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'services/x/a.py', line: 1, text: `x = 1  ${PY_TYPE_IGNORE}[   ]` }]).length,
    1,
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
  assert.equal(
    checkRatchetCeilings({ baseGoBaselineText: baseGo, targetGoBaselineText: JSON.stringify({ entries: {} }) }).length,
    1,
  )
  const nullEntryRes = checkRatchetCeilings({ baseGoBaselineText: baseGo, targetGoBaselineText: JSON.stringify({ entries: [null] }) })
  assert.equal(nullEntryRes.length, 1)
  assert.equal(nullEntryRes[0].rule, 'ratchet_loosened')

  // Deleting a 0 ceiling or using non-integer expressions must fail closed
  const zeroSpec = 'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 0,\n})\n'
  for (const bypass of [
    'export const BASELINE_CEILINGS = Object.freeze({})\n',
    'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: Infinity,\n})\n',
    'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 0 + 99,\n})\n',
    'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 0x10,\n})\n',
    'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: Number(5),\n})\n',
    'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 0,\n  /* }) */\n  routingBlocks: 99,\n})\n',
    'export const BASELINE_CEILINGS = Object.freeze({\n  routingBlocks: 0, // })\n  routingBlocks: 99,\n})\n',
  ]) {
    assert.equal(checkRatchetCeilings({ baseSpecText: zeroSpec, targetSpecText: bypass }).length, 1, bypass)
  }
})

test('lexer, multi-line signatures, whitespace skips, and hunk parsing handle edge cases', () => {
  // Multi-line block comment suppression is caught when full file content is supplied
  const blockContent = ['/*', ` * ${ESLINT_DISABLE}`, ' */', 'const x = 1'].join('\n')
  const blockHits = findUnreasonedSuppressionsInDiff(
    [{ file: 'web/src/a.ts', line: 2, text: ` * ${ESLINT_DISABLE}` }],
    new Map([['web/src/a.ts', blockContent]]),
  )
  assert.equal(blockHits.length, 1)

  // Multi-line strings and regex character classes do not trigger false positives
  const rawGo = `package p\nvar s = \`\n${NOLINT}\n\`\n`
  assert.equal(
    findUnreasonedSuppressionsInDiff(
      [{ file: 'pkg/a.go', line: 3, text: NOLINT }],
      new Map([['pkg/a.go', rawGo]]),
    ).length,
    0,
  )
  const pyTriple = `doc = """\n${PY_NOQA}\n"""\n`
  assert.equal(
    findUnreasonedSuppressionsInDiff(
      [{ file: 'services/x/a.py', line: 2, text: PY_NOQA }],
      new Map([['services/x/a.py', pyTriple]]),
    ).length,
    0,
  )
  assert.equal(
    findUnreasonedSuppressionsInDiff([{ file: 'web/src/a.ts', line: 1, text: `const re = /[/*]${ESLINT_DISABLE}/` }]).length,
    0,
  )

  // Multi-line raw/triple-quoted string fixtures containing skip syntax do not false-positive
  const goSkipFixture = `package p\nvar fixture = \`\n\t${SKIP_CALL}()\n\`\n`
  assert.equal(
    findBareSkipsInDiff(
      [{ file: 'pkg/a_test.go', line: 3, text: `\t${SKIP_CALL}()` }],
      new Map([['pkg/a_test.go', goSkipFixture]]),
    ).length,
    0,
  )
  const pySkipFixture = `sample = """\n${PY_UNI_SKIP}()\n"""\n`
  assert.equal(
    findBareSkipsInDiff(
      [{ file: 'services/x/test_a.py', line: 2, text: `${PY_UNI_SKIP}()` }],
      new Map([['services/x/test_a.py', pySkipFixture]]),
    ).length,
    0,
  )
  // Valid multi-line lint disable with reason on continuation line passes
  const validMultiBlock = [`/* ${ESLINT_DISABLE} no-console --`, ' * needed for cli output', ' */'].join('\n')
  assert.equal(
    findUnreasonedSuppressionsInDiff(
      [{ file: 'web/src/a.ts', line: 1, text: `/* ${ESLINT_DISABLE} no-console --` }],
      new Map([['web/src/a.ts', validMultiBlock]]),
    ).length,
    0,
  )
  // Prose comments mentioning lint directives do not false-positive
  assert.equal(
    findUnreasonedSuppressionsInDiff([
      { file: 'web/src/a.ts', line: 1, text: `// Avoid ${ESLINT_DISABLE} here` },
    ]).length,
    0,
  )
  // Multi-line lint disable with only bare asterisk continuation still fails
  const bareStarMultiBlock = [`/* ${ESLINT_DISABLE} no-console --`, ' * ', ' */'].join('\n')
  assert.equal(
    findUnreasonedSuppressionsInDiff(
      [{ file: 'web/src/a.ts', line: 1, text: `/* ${ESLINT_DISABLE} no-console --` }],
      new Map([['web/src/a.ts', bareStarMultiBlock]]),
    ).length,
    1,
  )
  // Compliant directive starting on line 2+ inside a multi-line block comment passes
  const line2Disable = ['/*', ` * ${ESLINT_DISABLE} no-console --`, ' * needed for CLI output', ' */'].join('\n')
  assert.equal(
    findUnreasonedSuppressionsInDiff(
      [{ file: 'web/src/a.ts', line: 2, text: ` * ${ESLINT_DISABLE} no-console --` }],
      new Map([['web/src/a.ts', line2Disable]]),
    ).length,
    0,
  )
  const line2TsExpect = ['/*', ` * ${'@ts-expect-error'}`, ' * upstream type bug', ' */'].join('\n')
  assert.equal(
    findUnreasonedSuppressionsInDiff(
      [{ file: 'web/src/a.ts', line: 2, text: ` * ${'@ts-expect-error'}` }],
      new Map([['web/src/a.ts', line2TsExpect]]),
    ).length,
    0,
  )
  // Postfix ++ followed by division does not swallow trailing suppression comments
  assert.equal(
    findUnreasonedSuppressionsInDiff([
      { file: 'web/src/a.ts', line: 1, text: `const z = x++ / y // ${ESLINT_DISABLE}` },
    ]).length,
    1,
  )
  // Second unreasoned directive on the same line after a compliant one is still caught
  assert.equal(
    findUnreasonedSuppressionsInDiff([
      { file: 'web/src/a.ts', line: 1, text: `/* ${ESLINT_DISABLE} no-console -- valid */ /* ${ESLINT_DISABLE} no-any */` },
    ]).length,
    1,
  )
  // Repeated slashes cannot satisfy @ts-ignore reason length
  assert.equal(
    findUnreasonedSuppressionsInDiff([
      { file: 'web/src/a.ts', line: 1, text: `// ${TS_IGNORE} ////` },
    ]).length,
    1,
  )
  // Punctuation-only reasons and trailing unreasoned duplicates fail
  for (const [file, text] of [
    ['web/src/a.ts', `/* ${ESLINT_DISABLE} no-console -- //// */`],
    ['web/src/a.ts', `// ${TS_IGNORE} a///`],
    ['web/src/a.ts', `// ${TS_IGNORE} valid reason // ${TS_IGNORE}`],
    ['pkg/a.go', `x() ${NOLINT}:errcheck // ////`],
    ['services/x/a.py', `x = 1  ${PY_TYPE_IGNORE}  # ////`],
    ['services/x/a.py', `x = 1  ${PY_NOQA}: E402  ${PY_NOQA}`],
  ]) {
    assert.equal(findUnreasonedSuppressionsInDiff([{ file, line: 1, text }]).length, 1, text)
  }

  // Whitespace-only skip reasons fail
  assert.equal(
    findBareSkipsInDiff([{ file: 'pkg/a_test.go', line: 2, text: `\t${SKIP_CALL}("   ")` }]).length,
    1,
  )
  assert.equal(
    findBareSkipsInDiff([{ file: 'services/x/test_x.py', line: 2, text: `${PY_UNI_SKIP}("   ")` }]).length,
    1,
  )

  // Comma in test name, single-arg arrow, and multi-line Python signature
  assert.equal(
    findEmptyTests('pkg/a_test.go', 'package p\nfunc TestX(t *testing.T) { t.Run("a, b", func(t *testing.T) {}) }\n').length,
    1,
  )
  assert.equal(findEmptyTests('web/src/a.test.ts', 'test("a, b", x => {})\n').length, 1)
  assert.equal(findEmptyTests('services/x/test_x.py', 'def test_a(\n    x,\n):\n    pass\n').length, 1)
  assert.equal(
    findEmptyTests('pkg/a_test.go', 'package p\nvar s = `\nfunc TestBlank(t *testing.T) {}\n`\n').length,
    0,
  )

  // Added line starting with ++ inside a hunk (diff line `+++i`) is preserved with accurate line numbers
  const diff = [
    'diff --git a/web/src/a.ts b/web/src/a.ts',
    '--- a/web/src/a.ts',
    '+++ b/web/src/a.ts',
    '@@ -1,2 +1,4 @@',
    ' const a = 1',
    '+++i',
    '+const b = 2',
    ' const c = 3',
  ].join('\n')
  const { addedEntries } = parseUnifiedDiffAddedLines(diff)
  assert.deepEqual(addedEntries, [
    { file: 'web/src/a.ts', line: 2, text: '++i' },
    { file: 'web/src/a.ts', line: 3, text: 'const b = 2' },
  ])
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
