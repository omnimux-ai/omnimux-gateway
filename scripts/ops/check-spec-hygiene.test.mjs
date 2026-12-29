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
      'muse20-ok.json': {
        model_id: 'muse20-ok',
        family: 'video',
        gateway: { profile: 'muse20_openai_video', operations: ['text_to_video'] },
        sources: [{ claim: 'contract', url: 'repo:plugins/tasks/sora/plugin.js', quote: 'decodeMuse20OpenAIVideo' }],
      },
    },
    {
      'relay/channel/task/apimart/video_contract.go': 'func operationAllowed() bool { return true }\n',
      'plugins/tasks/sora/plugin.js': 'function decodeMuse20OpenAIVideo() {}\n',
    },
  )
  try {
    const res = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['video-ok.json', 'muse20-ok.json']),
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

test('blocks MVP or phased-restricted specs unless partial, line_restricted, and service_notes are all set', () => {
  const { root, specsDir, cleanup } = setupFixture(
    {
      'mvp-documented.json': {
        model_id: 'mvp-documented',
        family: 'image',
        capability: '图像生成（文生图 MVP）',
        operations: ['text_to_image'],
        status: 'documented',
        unknowns: ['参考图二期'],
        reference_images: { min: 0, max: 0, source_claim: 'MVP 文生图' },
      },
      'repo-t2i-no-keyword.json': {
        model_id: 'repo-t2i-no-keyword',
        family: 'image',
        operations: ['text_to_image'],
        status: 'documented',
        reference_images: { min: 0, max: 0 },
        sources: [{ claim: 'JSON validator', url: 'repo:relay/mvp.go', quote: 'func validateMVP() {}' }],
      },
      'mvp-compliant.json': {
        model_id: 'mvp-compliant',
        family: 'image',
        capability: '图像生成（文生图 MVP）',
        operations: ['text_to_image'],
        status: 'partial',
        basis: 'line_restricted',
        service_notes: '当前公开线路仅提供文生图 MVP，暂未开放参考图输入。',
        reference_images: { min: 0, max: 0, source_claim: 'MVP 文生图，参考图二期' },
        sources: [{ claim: 'MVP limit', url: 'repo:relay/mvp.go', quote: 'func validateMVP() {}' }],
      },
    },
    { 'relay/mvp.go': 'package relay\nfunc validateMVP() {}\n' },
  )
  try {
    const res = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['mvp-documented.json', 'repo-t2i-no-keyword.json', 'mvp-compliant.json']),
    })
    assert.equal(res.ok, false)
    assert.equal(res.counts.undisclosedMvpRestrictions, 2)
    assert.ok(res.failures.some((msg) => msg.includes('mvp-documented.json') && msg.includes('status="documented"')))
    assert.ok(res.failures.some((msg) => msg.includes('mvp-documented.json') && msg.includes('basis="line_restricted"')))
    assert.ok(res.failures.some((msg) => msg.includes('mvp-documented.json') && msg.includes('service_notes')))
    assert.ok(res.failures.some((msg) => msg.includes('repo-t2i-no-keyword.json') && msg.includes('undisclosed_mvp_restriction')))
    assert.ok(!res.failures.some((msg) => msg.includes('mvp-compliant.json')))
  } finally {
    cleanup()
  }
})

test('does not false-positive on vendor-native official narrow specs or official https quotes', () => {
  const { root, specsDir, cleanup } = setupFixture({
    'vendor-t2i.json': {
      model_id: 'vendor-t2i',
      family: 'image',
      capability: 'Pure text-to-image vendor model',
      operations: ['text_to_image'],
      status: 'documented',
      basis: 'vendor_official',
      reference_images: { min: 0, max: 0, source_claim: 'Vendor docs specify 0 reference images' },
      sources: [
        {
          claim: 'Vendor docs confirm Phase 1 text-only scope; 暂不支持参考图',
          url: 'https://example.com/docs/vendor-t2i',
          quote: 'Phase 1 supports text input only; 暂不支持参考图',
          retrieved_at: '2026-12-08',
        },
      ],
    },
  })
  try {
    const res = evaluateSpecHygiene({
      specsDir,
      rootDir: root,
      changedFiles: new Set(['vendor-t2i.json']),
      strict: true,
    })
    assert.equal(res.ok, true)
    assert.equal(res.counts.undisclosedMvpRestrictions, 0)
    assert.deepEqual(res.failures, [])
  } finally {
    cleanup()
  }
})
