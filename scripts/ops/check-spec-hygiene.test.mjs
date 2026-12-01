import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { evaluateSpecHygiene } from './check-spec-hygiene.mjs'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'

function setupFixture(specs, extraFiles = {}) {
  const root = mkdtempSync(join(tmpdir(), 'spec-hygiene-'))
  const specsDir = join(root, 'docs/model-governance/specs')
  mkdirSync(specsDir, { recursive: true })
  for (const [rel, content] of Object.entries(extraFiles)) {
    const abs = join(root, rel)
    mkdirSync(join(abs, '..'), { recursive: true })
    writeFileSync(abs, content, 'utf8')
  }
  for (const [name, obj] of Object.entries(specs)) {
    writeFileSync(join(specsDir, name), typeof obj === 'string' ? obj : JSON.stringify(obj, null, 2), 'utf8')
  }
  return { root, specsDir, cleanup: () => rmSync(root, { recursive: true, force: true }) }
}

test('accepts clean spec with verifiable repo source and neutral billing notes', () => {
  const { root, specsDir, cleanup } = setupFixture(
    {
      'clean-llm.json': {
        model_id: 'clean-llm',
        family: 'llm',
        operations: ['chat_completion', 'deep_thinking'],
        reasoning_efforts: { low: 'low', high: 'high' },
        default_reasoning_effort: 'high',
        sources: [{ claim: 'supports chat', url: 'repo:relay/clean.go', quote: 'type CleanAdaptor struct{}' }],
        billing: { notes: { zh: '按官方零售价计费', en: 'Official retail price' } },
      },
    },
    { 'relay/clean.go': 'package relay\ntype CleanAdaptor struct{}\n' },
  )
  try {
    const res = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['clean-llm.json']),
      ceilings: { routingBlocks: 0, privateTermsSpecs: 0, danglingRepoSources: 0, repoQuoteMismatches: 0 },
      strict: true,
    })
    assert.equal(res.ok, true)
    assert.deepEqual(res.failures, [])
    assert.deepEqual(res.advisories, [])
  } finally {
    cleanup()
  }
})

test('rejects routing block, supplier terms, dangling repo source, and mismatched quote on changed spec', () => {
  const { root, specsDir, cleanup } = setupFixture(
    {
      'dirty-model.json': {
        model_id: 'dirty-model',
        family: 'llm',
        routing: [{ channel_id: 99, group: 'dirty-economy' }],
        sources: [
          { claim: 'missing', url: 'repo:.reports/probes/dirty.json', quote: 'passed' },
          { claim: 'directory', url: 'repo:relay', quote: 'package' },
          { claim: 'mismatch', url: 'repo:relay/sample.go', quote: 'nonexistent quote' },
        ],
        notes: `Uses ${SUPPLIER_TERMS[3]} relay and ops fx`,
      },
    },
    { 'relay/sample.go': 'package relay\n// actual line\n' },
  )
  try {
    const res = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['dirty-model.json']),
      ceilings: { routingBlocks: 10, privateTermsSpecs: 10, danglingRepoSources: 10, repoQuoteMismatches: 10 },
    })
    assert.equal(res.ok, false)
    assert.equal(res.counts.routingBlocks, 1)
    assert.equal(res.counts.privateTermsSpecs, 1)
    assert.equal(res.counts.danglingRepoSources, 2)
    assert.equal(res.counts.repoQuoteMismatches, 1)
    assert.equal(res.failures.length, 5)
  } finally {
    cleanup()
  }
})

test('enforces global ratchet ceiling even when changedFiles is null (shallow clone)', () => {
  const { root, specsDir, cleanup } = setupFixture({
    'legacy.json': {
      model_id: 'legacy',
      family: 'llm',
      routing: [{ group: 'old' }],
    },
  })
  try {
    const res = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: null,
      ceilings: { routingBlocks: 0, privateTermsSpecs: 0, danglingRepoSources: 0, repoQuoteMismatches: 0 },
    })
    assert.equal(res.ok, false)
    assert.match(res.failures[0], /ratchet exceeded/)
  } finally {
    cleanup()
  }
})

test('allows registered gateway.profile and relay/channel/task code paths without false positive', () => {
  const { root, specsDir, cleanup } = setupFixture(
    {
      'video-ok.json': {
        model_id: 'video-ok',
        family: 'video',
        gateway: { profile: 'apimart_video', operations: ['text_to_video'] },
        sources: [{ claim: 'contract', url: 'repo:relay/channel/task/apimart/video_contract.go', quote: 'operationAllowed' }],
      },
    },
    { 'relay/channel/task/apimart/video_contract.go': 'func operationAllowed() bool { return true }\n' },
  )
  try {
    const res = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['video-ok.json']),
      ceilings: { routingBlocks: 0, privateTermsSpecs: 0, danglingRepoSources: 0, repoQuoteMismatches: 0 },
    })
    assert.equal(res.ok, true)
  } finally {
    cleanup()
  }
})

test('reports advisory findings for missing reasoning_efforts and group-coupled billing.notes, failing only in strict mode', () => {
  const { root, specsDir, cleanup } = setupFixture({
    'advisory.json': {
      model_id: 'advisory',
      family: 'llm',
      operations: ['chat_completion', 'deep_thinking'],
      billing: { notes: { zh: '按 6 折 economy 分组计价' } },
    },
  })
  try {
    const nonStrict = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['advisory.json']),
      ceilings: { routingBlocks: 0, privateTermsSpecs: 0, danglingRepoSources: 0, repoQuoteMismatches: 0 },
      strict: false,
    })
    assert.equal(nonStrict.ok, true)
    assert.equal(nonStrict.advisories.length, 2)

    const strictRes = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['advisory.json']),
      ceilings: { routingBlocks: 0, privateTermsSpecs: 0, danglingRepoSources: 0, repoQuoteMismatches: 0 },
      strict: true,
    })
    assert.equal(strictRes.ok, false)
    assert.equal(strictRes.failures.length, 2)
  } finally {
    cleanup()
  }
})

test('exempts llm deep_thinking reasoning_efforts advisory when unknowns explicitly documents the gap', () => {
  const { root, specsDir, cleanup } = setupFixture({
    'documented-gap.json': {
      model_id: 'documented-gap',
      family: 'llm',
      operations: ['chat_completion', 'deep_thinking'],
      unknowns: ['reasoning_efforts：官方未单独公布 reasoning_effort 档位枚举。'],
    },
  })
  try {
    const strictRes = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['documented-gap.json']),
      ceilings: { routingBlocks: 0, privateTermsSpecs: 0, danglingRepoSources: 0, repoQuoteMismatches: 0 },
      strict: true,
    })
    assert.equal(strictRes.ok, true)
    assert.deepEqual(strictRes.advisories, [])
  } finally {
    cleanup()
  }
})

test('blocks free-text internal channel IDs, type IDs, and broken internal doc filenames', () => {
  const { root, specsDir, cleanup } = setupFixture({
    'leak-channel.json': { model_id: 'leak-channel', notes: '路由至专线（渠道 68）' },
    'leak-type.json': { model_id: 'leak-type', notes: 'VolcEngine type 45 线路' },
    'leak-doc.json': { model_id: 'leak-doc', unknowns: ['网关透传渠道-social-models-zh.md §5'] },
  })
  try {
    const strictRes = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['leak-channel.json', 'leak-type.json', 'leak-doc.json']),
      ceilings: { routingBlocks: 0, privateTermsSpecs: 0, danglingRepoSources: 0, repoQuoteMismatches: 0 },
      strict: true,
    })
    assert.equal(strictRes.ok, false)
    assert.equal(strictRes.counts.privateTermsSpecs, 3)
    assert.ok(strictRes.failures.some((msg) => msg.includes('leak-channel.json') && msg.includes('non-public/reseller term')))
    assert.ok(strictRes.failures.some((msg) => msg.includes('leak-type.json') && msg.includes('non-public/reseller term')))
    assert.ok(strictRes.failures.some((msg) => msg.includes('leak-doc.json') && msg.includes('non-public/reseller term')))
  } finally {
    cleanup()
  }
})
