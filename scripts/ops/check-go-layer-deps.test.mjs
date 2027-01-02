import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { checkGoLayerDeps, parseGoImports } from './check-go-layer-deps.mjs'

test('current repository satisfies go-layer-deps-baseline.json with zero new reverse edges', () => {
  const res = checkGoLayerDeps()
  assert.equal(res.ok, true, `unexpected reverse edges: ${JSON.stringify(res.addedViolations)}`)
  assert.equal(res.addedViolations.length, 0)
  assert.equal(res.staleEntries.length, 0)
  assert.equal(res.discovered.length, 7)
})

test('parseGoImports handles single, grouped, aliased, and commented imports accurately', () => {
  const src = [
    'package model',
    '// import "example.com/app/service/commented"',
    '/* import "example.com/app/relay/blocked" */',
    'import alias "example.com/app/common"; import "example.com/app/controller"',
    'import (',
    '  _ "example.com/app/types"',
    '  // "example.com/app/service/ignored"',
    '  "example.com/app/model/sub"',
    ')',
    'var decoy = `import "example.com/app/router"`',
    'var multiDecoy = `',
    'import "example.com/app/service/in_raw_string"',
    'import (',
    '  "example.com/app/relay/in_raw_block"',
    ')',
    '`',
  ].join('\n')
  assert.deepEqual(parseGoImports(src), [
    'example.com/app/common',
    'example.com/app/controller',
    'example.com/app/model/sub',
    'example.com/app/types',
  ])
})

test('checkGoLayerDeps catches new lower->upper edges, ignores tests and standalone modules, and flags stale entries', () => {
  const dir = mkdtempSync(join(tmpdir(), 'omnimux-go-layer-test-'))
  try {
    mkdirSync(join(dir, 'model'), { recursive: true })
    mkdirSync(join(dir, 'service'), { recursive: true })
    mkdirSync(join(dir, 'relaykit/pkg'), { recursive: true })
    mkdirSync(join(dir, 'tokenkit'), { recursive: true })
    mkdirSync(join(dir, 'scripts/ops'), { recursive: true })

    writeFileSync(join(dir, 'go.mod'), 'module example.com/app\n\ngo 1.26\n')
    // Allowed direction: service -> model
    writeFileSync(join(dir, 'service/ok.go'), 'package service\nimport "example.com/app/model"\n')
    // Ignored: *_test.go and standalone modules
    writeFileSync(join(dir, 'model/ok_test.go'), 'package model\nimport "example.com/app/service"\n')
    writeFileSync(join(dir, 'relaykit/pkg/x.go'), 'package pkg\nimport "example.com/app/service"\n')
    writeFileSync(join(dir, 'tokenkit/x.go'), 'package tokenkit\nimport "example.com/app/controller"\n')
    // Commented reverse import ignored
    writeFileSync(join(dir, 'model/comment.go'), 'package model\n// import "example.com/app/service"\n')
    // Baseline contains one stale entry
    const baselinePath = join(dir, 'scripts/ops/go-layer-deps-baseline.json')
    writeFileSync(
      baselinePath,
      JSON.stringify({
        version: 1,
        lowerLayers: ['model', 'common', 'pkg', 'constant', 'dto', 'types'],
        upperLayers: ['service', 'relay', 'controller', 'router', 'middleware'],
        entries: [{ source: 'model/old.go', target: 'service/old', origin: 'fork-debt' }],
      }),
    )

    const staleAdvisory = checkGoLayerDeps({ repoRoot: dir, baselinePath, strictPrune: false })
    assert.equal(staleAdvisory.ok, true)
    assert.equal(staleAdvisory.staleEntries.length, 1)

    const staleStrict = checkGoLayerDeps({ repoRoot: dir, baselinePath, strictPrune: true })
    assert.equal(staleStrict.ok, false)
    assert.equal(staleStrict.staleEntries.length, 1)

    // New reverse import triggers failure
    writeFileSync(join(dir, 'model/bad.go'), 'package model\nimport "example.com/app/service/billing"\n')
    const violation = checkGoLayerDeps({ repoRoot: dir, baselinePath })
    assert.equal(violation.ok, false)
    assert.deepEqual(violation.addedViolations, [{ source: 'model/bad.go', target: 'service/billing' }])
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
