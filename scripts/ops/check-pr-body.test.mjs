import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { checkPublicBoundary, REQUIRED_HEADINGS, validatePrBody } from './check-pr-body.mjs'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'

const REPO_ROOT = resolve(fileURLToPath(new URL('../..', import.meta.url)))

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

test('rejects internal report-dir paths, host user paths, and supplier reseller leaks', () => {
  const hostUserPrefix = ['', 'Users', ''].join('/')
  const internalReportsPath = ['.reports', 'x.json'].join('/')
  const leaky = makeValidPrBody({
    extraDocs: `检查 ${hostUserPrefix}demo/${internalReportsPath} 与 ${SUPPLIER_TERMS[3]} 配置`,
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

test('fork-hard-gates.md and lessons.md stay within size and public-boundary budgets', () => {
  const hardGatesPath = resolve(REPO_ROOT, '.agents/rules/fork-hard-gates.md')
  const hardGatesBytes = Buffer.byteLength(readFileSync(hardGatesPath, 'utf8'), 'utf8')
  assert.ok(hardGatesBytes < 4096, `fork-hard-gates.md must stay < 4096 bytes, got ${hardGatesBytes}`)

  const lessonsPath = resolve(REPO_ROOT, '.agents/rules/lessons.md')
  const lessonsText = readFileSync(lessonsPath, 'utf8')
  const lessonsLines = lessonsText.split('\n').length
  const lessonsBytes = Buffer.byteLength(lessonsText, 'utf8')
  const hostUserPrefix = ['', 'Users', ''].join('/')
  assert.ok(lessonsLines <= 200, `lessons.md must stay <= 200 lines, got ${lessonsLines}`)
  assert.ok(lessonsBytes <= 16384, `lessons.md must stay <= 16384 bytes, got ${lessonsBytes}`)
  assert.equal(lessonsText.includes('.reports/'), false)
  assert.equal(lessonsText.includes(hostUserPrefix), false)
  assert.equal(lessonsText.includes('\u00b7'), false)
})

test('checkPublicBoundary rejects private ops refs, signing identities, Keychain services, extra suppliers, and cost terms', () => {
  const opsRef = ['omnimux', 'ops'].join('-')
  const signing = `Developer ID Application: Test Dev (${['ABC', '1234567'].join('')})`
  const kc = ['omnimux', 'production', 'session_secret'].join('/')
  const extraSupplier = ['social', 'data', 'tikhub'].join('-')
  const cost = '上游参考' + '成本 $0.01'
  const margin = '30% approved ' + 'margin'

  assert.equal(checkPublicBoundary('Clean PR summary with technical counts.').length, 0)
  assert.ok(checkPublicBoundary(`Synced with ${opsRef}`).some((f) => f.includes('private ops/infra')))
  assert.ok(checkPublicBoundary(`Cert: ${signing}`).some((f) => f.includes('Apple signing')))
  assert.ok(checkPublicBoundary(`Keychain ${kc}`).some((f) => f.includes('Keychain')))
  assert.ok(checkPublicBoundary(`Channel ${extraSupplier}`).some((f) => f.includes('supplier term')))
  assert.ok(checkPublicBoundary(cost).some((f) => f.includes('internal ops/cost/channel')))
  assert.ok(checkPublicBoundary(margin).some((f) => f.includes('internal ops/cost/channel')))
})
