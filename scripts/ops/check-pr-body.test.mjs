import assert from 'node:assert/strict'
import test from 'node:test'
import { REQUIRED_HEADINGS, validatePrBody } from './check-pr-body.mjs'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'

function makeValidPrBody({ extraDocs = '', filesLine = '| `README.md` | 更新说明 |' } = {}) {
  return REQUIRED_HEADINGS.map((h) => {
    if (h === '## Files') {
      return `${h}\n\n| Path | Why |\n| --- | --- |\n${filesLine}`
    }
    if (h === '## Documentation impact') {
      return `${h}\n\n- Changed behavior, updated docs, and evidence, or reason docs are unaffected: 已同步\n${extraDocs}`
    }
    return `${h}\n\n- 实测内容`
  }).join('\n\n')
}

test('passes a complete PR body without boundary violations', () => {
  const res = validatePrBody(makeValidPrBody())
  assert.equal(res.ok, true)
  assert.deepEqual(res.failures, [])
})

test('rejects missing headings and unreplaced placeholders', () => {
  const broken = makeValidPrBody().replace('## Risks\n\n- 实测内容', '').replace('实测内容', '<TO BE FILLED>')
  const res = validatePrBody(broken)
  assert.equal(res.ok, false)
  assert.ok(res.failures.some((f) => f.includes('missing required heading: ## Risks')))
  assert.ok(res.failures.some((f) => f.includes('unreplaced template placeholder')))
})

test('rejects .reports/, host user paths, and supplier reseller leaks', () => {
  const hostUserPrefix = ['', 'Users', ''].join('/')
  const leaky = makeValidPrBody({
    extraDocs: `检查 ${hostUserPrefix}demo/.reports/x.json 与 ${SUPPLIER_TERMS[3]} 配置`,
  })
  const res = validatePrBody(leaky)
  assert.equal(res.ok, false)
  assert.ok(res.failures.some((f) => f.includes('.reports/')))
  assert.ok(res.failures.some((f) => f.includes(hostUserPrefix)))
  assert.ok(res.failures.some((f) => f.includes('supplier term')))
})

test('requires 4 cross-repo tracking items when contracts.json or specs are changed', () => {
  const missingTracking = makeValidPrBody({
    filesLine: '| `modelcontracts/contracts.json` | 重新生成契约 |',
  })
  const failRes = validatePrBody(missingTracking)
  assert.equal(failRes.ok, false)
  assert.ok(failRes.failures.some((f) => f.includes('cross-repo tracking subfields')))

  const withTracking = makeValidPrBody({
    filesLine: '| `modelcontracts/contracts.json` | 重新生成契约 |',
    extraDocs: [
      '- 受影响页面：无新增页面',
      '- 关联文档 PR 或任务：无',
      '- 当前状态：无需同步',
      '- 发布验收条件：核对 /api/pricing',
    ].join('\n'),
  })
  const passRes = validatePrBody(withTracking, { contractChanged: true })
  assert.equal(passRes.ok, true)
})
