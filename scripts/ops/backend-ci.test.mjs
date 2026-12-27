import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'

import {
  DEFAULT_WEIGHTS_PATH,
  EXTRA_MODULES,
  SCHEMA_VERSION,
  aggregateEvidence,
  chunkTestNames,
  createGoTestJsonCollector,
  loadWeights,
  parseTestList,
  partitionTests,
  sha256Json,
} from './backend-ci.mjs'

const COMMIT_A = 'a'.repeat(40)
const COMMIT_B = 'b'.repeat(40)

function withTempDir(fn) {
  const dir = mkdtempSync(join(tmpdir(), 'backend-ci-test-'))
  try {
    return fn(dir)
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
}

function makeFastManifest(overrides = {}) {
  const rootModule = 'example.com/app'
  return {
    schema_version: SCHEMA_VERSION,
    kind: 'fast',
    source: COMMIT_A,
    root_module: rootModule,
    all_root_packages: [
      `${rootModule}/common`,
      `${rootModule}/controller`,
      `${rootModule}/model`,
      `${rootModule}/service`,
    ],
    excluded_packages: ['./controller', './service'],
    tested_root_packages: [`${rootModule}/common`, `${rootModule}/model`],
    extra_modules: [...EXTRA_MODULES],
    duration_ms: 1200,
    ok: true,
    error: null,
    ...overrides,
  }
}

function makeShardManifests(pkg, tests, total = 2, overrides = {}) {
  const sorted = [...tests].sort()
  const inventorySha = sha256Json(sorted)
  const partition = partitionTests(sorted, total)
  const weightsSha = '1'.repeat(64)
  return partition.assignments.map((assigned, idx) => {
    const executed = {}
    for (const name of assigned) executed[name] = 'pass'
    return {
      schema_version: SCHEMA_VERSION,
      kind: 'shard',
      source: COMMIT_A,
      package: pkg,
      shard_index: idx + 1,
      shard_total: total,
      inventory: sorted,
      inventory_sha256: inventorySha,
      weights_sha256: weightsSha,
      partition_sha256: partition.partitionSha256,
      assigned,
      executed,
      counts: { assigned: assigned.length, passed: assigned.length, skipped: 0, failed: 0 },
      failed_tests: [],
      failed_events: 0,
      chunks: 1,
      exit_code: 0,
      duration_ms: 800 + idx * 50,
      ok: true,
      error: null,
      ...overrides,
    }
  })
}

function writeManifest(dir, subdir, filename, value) {
  const targetDir = join(dir, subdir)
  mkdirSync(targetDir, { recursive: true })
  writeFileSync(join(targetDir, filename), `${JSON.stringify(value, null, 2)}\n`, 'utf8')
}

test('parseTestList parses valid Test/Example/Fuzz lines and fails closed on invalid input', () => {
  const parsed = parseTestList('TestBeta\nExampleOne\nFuzzParse\nTestAlpha\nok\texample.com/app\t0.01s\n')
  assert.deepEqual(parsed, ['ExampleOne', 'FuzzParse', 'TestAlpha', 'TestBeta'])

  assert.throws(() => parseTestList(''), /zero tests/)
  assert.throws(() => parseTestList('ok\texample.com/app\t0.01s\n'), /zero tests/)
  assert.throws(() => parseTestList('TestAlpha\nTestAlpha\n'), /Duplicate/)
  assert.throws(() => parseTestList('TestAlpha/Sub\n'), /Unexpected/)
  assert.throws(() => parseTestList('?   \texample.com/app\t[no test files]\n'), /Unexpected/)
})

test('loadWeights validates the committed weights file and rejects malformed configs', () => {
  const loaded = loadWeights(DEFAULT_WEIGHTS_PATH)
  assert.equal(loaded.config.schema_version, 1)
  assert.ok(loaded.config.default_weight_ms > 0)
  assert.match(loaded.sha256, /^[0-9a-f]{64}$/)
  assert.ok(loaded.config.packages['./controller'])
  assert.ok(loaded.config.packages['./service'])

  withTempDir((dir) => {
    const badPath = join(dir, 'bad.json')
    writeFileSync(badPath, JSON.stringify({ schema_version: 2, default_weight_ms: 100, packages: {} }))
    assert.throws(() => loadWeights(badPath), /schema_version/)

    writeFileSync(
      badPath,
      JSON.stringify({ schema_version: 1, default_weight_ms: 100, packages: { controller: { TestA: 10 } } }),
    )
    assert.throws(() => loadWeights(badPath), /Invalid relative Go package path/)

    writeFileSync(
      badPath,
      JSON.stringify({ schema_version: 1, default_weight_ms: 100, packages: { './controller': { TestA: -5 } } }),
    )
    assert.throws(() => loadWeights(badPath), /Invalid weight/)
  })
})

test('partitionTests balances weighted tests deterministically with disjoint complete coverage', () => {
  const inventory = ['TestA', 'TestB', 'TestC', 'TestD', 'TestSlow']
  const weights = { TestSlow: 1000, TestRenamedIgnored: 9999 }

  const p2 = partitionTests(inventory, 2, weights, 100)
  const p2Again = partitionTests(inventory, 2, weights, 100)
  assert.equal(p2.partitionSha256, p2Again.partitionSha256)
  assert.deepEqual(p2.assignments, p2Again.assignments)
  assert.deepEqual(
    p2.assignments.flat().sort(),
    inventory,
  )
  assert.ok(p2.assignments[0].includes('TestSlow'))
  assert.equal(p2.assignments[0].length, 1)
  assert.equal(p2.assignments[1].length, 4)

  const p3 = partitionTests(['Test1', 'Test2', 'Test3', 'Test4', 'Test5', 'Test6'], 3, {}, 100)
  assert.deepEqual(p3.assignments.flat().sort(), ['Test1', 'Test2', 'Test3', 'Test4', 'Test5', 'Test6'])
  assert.deepEqual(p3.estimatedLoadsMs, [200, 200, 200])
})

test('chunkTestNames escapes names, splits under byte limit, and rejects oversized names', () => {
  const single = chunkTestNames(['TestOne', 'TestTwo'])
  assert.equal(single.length, 1)
  assert.equal(single[0].regex, '^(TestOne|TestTwo)$')

  const escaped = chunkTestNames(['TestA.B', 'TestC+D'])
  assert.equal(escaped[0].regex, '^(TestA\\.B|TestC\\+D)$')

  const split = chunkTestNames(['TestAlpha1', 'TestBravo2', 'TestCharlie3'], 28)
  assert.equal(split.length, 2)
  assert.equal(split[0].regex, '^(TestAlpha1|TestBravo2)$')
  assert.equal(split[1].regex, '^(TestCharlie3)$')
  assert.deepEqual(split.flatMap((c) => c.names), ['TestAlpha1', 'TestBravo2', 'TestCharlie3'])
  for (const chunk of split) {
    assert.ok(Buffer.byteLength(chunk.regex, 'utf8') <= 28)
  }

  assert.throws(() => chunkTestNames(['TestVeryLongIdentifierName'], 12), /exceeds maxRegexBytes/)
})

test('createGoTestJsonCollector handles pass, skip, cached output, subtest fail, package fail, and non-JSON', () => {
  const failureLogs = []
  const collector = createGoTestJsonCollector({
    onFailureOutput: (chunk) => failureLogs.push(chunk),
  })
  const lines = [
    JSON.stringify({ Action: 'run', Test: 'TestCached' }),
    JSON.stringify({ Action: 'output', Test: 'TestCached', Output: '=== RUN   TestCached\n' }),
    JSON.stringify({ Action: 'pass', Test: 'TestCached', Elapsed: 0 }),
    JSON.stringify({ Action: 'run', Test: 'TestSkipped' }),
    JSON.stringify({ Action: 'skip', Test: 'TestSkipped', Elapsed: 0.01 }),
    JSON.stringify({ Action: 'run', Test: 'TestParent' }),
    JSON.stringify({ Action: 'output', Test: 'TestParent/sub', Output: 'boom details\n' }),
    JSON.stringify({ Action: 'fail', Test: 'TestParent/sub', Elapsed: 0.02 }),
    JSON.stringify({ Action: 'fail', Test: 'TestParent', Elapsed: 0.03 }),
    JSON.stringify({ Action: 'fail', Package: 'example.com/app', Elapsed: 0.05 }),
    'not-json-garbage',
  ]
  for (const line of lines) collector.feedLine(line)

  const res = collector.finalize()
  assert.deepEqual(Object.fromEntries(res.executed), {
    TestCached: 'pass',
    TestSkipped: 'skip',
    TestParent: 'fail',
  })
  assert.equal(res.failedEvents, 3)
  assert.deepEqual(res.failedTests, ['<package>', 'TestParent', 'TestParent/sub'])
  assert.equal(res.parseErrors, 1)
  assert.equal(failureLogs.join(''), 'boom details\n')
})

test('aggregateEvidence succeeds on complete disjoint fast + sharded manifests', () => {
  withTempDir((dir) => {
    writeManifest(dir, 'backend-ci-1-fast', 'fast.json', makeFastManifest())
    const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2', 'TestC3', 'TestC4'])
    const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
    ctrl.forEach((m, i) => writeManifest(dir, `backend-ci-1-controller-${i + 1}`, `shard-controller-${i + 1}-of-2.json`, m))
    svc.forEach((m, i) => writeManifest(dir, `backend-ci-1-service-${i + 1}`, `shard-service-${i + 1}-of-2.json`, m))

    const { acceptance, summaryMd } = aggregateEvidence(
      {
        artifactsDir: dir,
        source: COMMIT_A,
        expects: ['./controller:2', './service:2'],
        requireFast: true,
      },
      { skipVerifySource: true },
    )
    assert.equal(acceptance.ok, true)
    assert.equal(acceptance.packages['./controller'].tests, 4)
    assert.equal(acceptance.packages['./service'].tests, 2)
    assert.match(summaryMd, /\| \.\/controller shard 1\/2 \|/)
    assert.match(summaryMd, /\| \.\/service shard 2\/2 \|/)
    assert.ok(!summaryMd.includes('·'))
    const saved = JSON.parse(readFileSync(join(dir, 'acceptance.json'), 'utf8'))
    assert.equal(saved.source, COMMIT_A)
  })
})

test('aggregateEvidence rejects incomplete, duplicated, mismatched, and failed manifests', () => {
  const cases = [
    {
      name: 'missing shard',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest())
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        writeManifest(dir, 'c1', 'c1.json', ctrl[0])
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /expected 2 shard manifests, found 1/,
    },
    {
      name: 'duplicate shard index',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest())
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        writeManifest(dir, 'c1a', 'c1.json', ctrl[0])
        writeManifest(dir, 'c1b', 'c1.json', ctrl[0])
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /duplicate shard index 1/,
    },
    {
      name: 'mismatched commit SHA',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest({ source: COMMIT_B }))
      },
      pattern: /does not match expected/,
    },
    {
      name: 'inventory mismatch across shards',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest())
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        ctrl[1].inventory = ['TestC1', 'TestC9']
        ctrl[1].inventory_sha256 = sha256Json(ctrl[1].inventory)
        ctrl.forEach((m, i) => writeManifest(dir, `c${i}`, `c${i}.json`, m))
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /inventory differs across shards/,
    },
    {
      name: 'partition hash mismatch',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest())
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        ctrl[1].partition_sha256 = 'f'.repeat(64)
        ctrl.forEach((m, i) => writeManifest(dir, `c${i}`, `c${i}.json`, m))
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /partition_sha256 differs across shards/,
    },
    {
      name: 'missing executed test',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest())
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        delete ctrl[0].executed[ctrl[0].assigned[0]]
        ctrl.forEach((m, i) => writeManifest(dir, `c${i}`, `c${i}.json`, m))
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /executed tests do not exactly match assigned tests/,
    },
    {
      name: 'subtest failure event recorded',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest())
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        ctrl[0].failed_events = 1
        ctrl[0].failed_tests = ['TestC1/sub']
        ctrl.forEach((m, i) => writeManifest(dir, `c${i}`, `c${i}.json`, m))
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /failure events or failed tests/,
    },
    {
      name: 'unexpected extra shard package',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest())
        const extra = makeShardManifests('./model', ['TestM1', 'TestM2'])
        writeManifest(dir, 'm1', 'm1.json', extra[0])
      },
      pattern: /Unexpected shard manifest for unconfigured package \.\/model/,
    },
    {
      name: 'fast manifest failed',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest({ ok: false, error: 'vet failed' }))
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        ctrl.forEach((m, i) => writeManifest(dir, `c${i}`, `c${i}.json`, m))
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /fast manifest did not succeed/,
    },
    {
      name: 'fast excluded packages mismatch',
      setup: (dir) => {
        writeManifest(dir, 'fast', 'fast.json', makeFastManifest({ excluded_packages: ['./controller'] }))
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        ctrl.forEach((m, i) => writeManifest(dir, `c${i}`, `c${i}.json`, m))
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /excluded_packages/,
    },
    {
      name: 'fast root package coverage gap',
      setup: (dir) => {
        writeManifest(
          dir,
          'fast',
          'fast.json',
          makeFastManifest({ tested_root_packages: ['example.com/app/common'] }),
        )
        const ctrl = makeShardManifests('./controller', ['TestC1', 'TestC2'])
        const svc = makeShardManifests('./service', ['TestS1', 'TestS2'])
        ctrl.forEach((m, i) => writeManifest(dir, `c${i}`, `c${i}.json`, m))
        svc.forEach((m, i) => writeManifest(dir, `s${i}`, `s${i}.json`, m))
      },
      pattern: /do not equal all_root_packages/,
    },
  ]

  for (const tc of cases) {
    withTempDir((dir) => {
      tc.setup(dir)
      assert.throws(
        () =>
          aggregateEvidence(
            {
              artifactsDir: dir,
              source: COMMIT_A,
              expects: ['./controller:2', './service:2'],
              requireFast: true,
            },
            { skipVerifySource: true },
          ),
        tc.pattern,
        tc.name,
      )
    })
  }
})
