import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { validateCnModelCatalog } from './check-cn-model-naming.mjs'

const REPO_ROOT = resolve(fileURLToPath(new URL('../..', import.meta.url)))

function loadRealCatalog() {
  return {
    catalog: JSON.parse(readFileSync(resolve(REPO_ROOT, 'common/cn_model_compliance.json'), 'utf8')),
    mirrorCatalog: JSON.parse(readFileSync(resolve(REPO_ROOT, 'web/src/lib/cn-model-compliance.json'), 'utf8')),
    contracts: JSON.parse(readFileSync(resolve(REPO_ROOT, 'modelcontracts/contracts.json'), 'utf8')),
  }
}

test('repository CN model compliance catalog passes all invariants', () => {
  const errors = validateCnModelCatalog(loadRealCatalog())
  assert.deepEqual(errors, [])
})

test('validateCnModelCatalog rejects forbidden terms, bad wire keys, mirror drift, and unclassified models', () => {
  const base = loadRealCatalog()
  const bad = structuredClone(base.catalog)
  bad.models.push({
    canonical_id: 'openai-future-9',
    display_name: 'Om GPT 9',
    wire_id: 'bad-wire-key',
  })
  const errors = validateCnModelCatalog({
    catalog: bad,
    mirrorCatalog: base.mirrorCatalog,
    contracts: { models: { 'unmapped-overseas-1': {} } },
  })
  assert.ok(errors.some((e) => e.includes('differs from common/cn_model_compliance.json')))
  assert.ok(errors.some((e) => e.includes('forbidden term "gpt"')))
  assert.ok(errors.some((e) => e.includes('must match')))
  assert.ok(errors.some((e) => e.includes('unclassified contract model "unmapped-overseas-1"')))
})

test('validateCnModelCatalog rejects duplicate wire keys and non-Om prefixes', () => {
  const base = loadRealCatalog()
  const bad = structuredClone(base.catalog)
  bad.models[0].display_name = 'Studio Image 9'
  bad.models[1].wire_id = bad.models[0].wire_id
  const errors = validateCnModelCatalog({
    catalog: bad,
    mirrorCatalog: bad,
    contracts: { models: {} },
  })
  assert.ok(errors.some((e) => e.includes('must start with "Om "')))
  assert.ok(errors.some((e) => e.includes('duplicate wire_id')))
})
