#!/usr/bin/env node
/**
 * Static preflight check for agent PR bodies before independent review / `gh pr create`.
 *
 * Enforces `.agents/github/PR.md`, `.agents/rules/development-workflow.md#文档影响`,
 * and `AGENTS.md` public-boundary rules in <1s without burning an agent review round.
 *
 * Usage:
 *   node scripts/ops/check-pr-body.mjs --file <path> [--contract-changed]
 *   cat pr.md | node scripts/ops/check-pr-body.mjs --file - [--contract-changed]
 */
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'

export const REQUIRED_HEADINGS = [
  '## Agent',
  '## Links',
  '## User request',
  '## Out of scope — refuse',
  '## Open gate — do not open unless all are satisfied',
  '## Kind',
  '## Issue facts',
  '## Change',
  '## Research',
  '### Duplicate / prior art',
  '### Docs and code',
  '### Alternatives considered',
  '## Files',
  '## Behavior',
  '## Documentation impact',
  '## Verification',
  '## Independent review',
  '## Risks',
  '## Scope check',
]

const PLACEHOLDER_PATTERNS = [/<TO BE FILLED/i, /<TO BE CONFIRMED/i, /<!--/]
const HOST_USER_PREFIX = ['', 'Users', ''].join('/')
const EXTRA_PR_SUPPLIER_TERMS = ['tikhub', 'geelark', 'zernio', 'tokens-flow', 'muse2api', 'social-data-tikhub']
const ALL_PR_SUPPLIER_TERMS = [...new Set([...SUPPLIER_TERMS, ...EXTRA_PR_SUPPLIER_TERMS])]
const SUPPLIER_MATCHER = new RegExp(`\\b(?:${ALL_PR_SUPPLIER_TERMS.join('|')})\\b`, 'i')
const PRIVATE_OPS_INFRA_RE =
  /omnimux-ops|railway-verify=[0-9a-f]{32,}|\/Volumes\/[^/\s]+\/[^/\s]+\/backups\//i
const APPLE_SIGNING_RE =
  /Developer ID Application:\s*[^\n"']*?\([A-Z0-9]{10}\)|CSC_NAME\s*[:=]\s*['"][^$'"]+\([A-Z0-9]{10}\)/
const KEYCHAIN_SERVICE_RE =
  /omnimux\/(?:production|staging)\/[A-Za-z0-9_.-]+|cloudflare\/omnimux-[A-Za-z0-9_.-]+|omnimux-cloudflare-[A-Za-z0-9_.-]+/
const COMMERCIAL_COST_RE =
  /\b\d+%\s*(?:approved\s+)?margin\b|margin\s+pricing|毛利率?\s*[:：]?\s*\d+%|上游参考成本|上游成本\s*[:：=]?\s*[$¥￥]?\s*\d+|采购底价|scripts\/ops\/(?:pricing-ledger|config-baseline|model-audit-ledger)|\.agent-reports\/|渠道\s*\d+|\bchannel[_-]?id\s*[:=]\s*\d+/i

export function extractSection(body, heading) {
  const lines = String(body || '').split('\n')
  const start = lines.findIndex((l) => l.trim() === heading)
  if (start === -1) return ''
  const out = []
  for (let i = start + 1; i < lines.length; i += 1) {
    if (lines[i].startsWith('## ')) break
    out.push(lines[i])
  }
  return out.join('\n')
}

export function checkPublicBoundary(body) {
  const text = String(body || '')
  const failures = []
  if (text.includes('.reports/')) {
    failures.push('public-boundary violation: contains ".reports/" path')
  }
  if (text.includes(HOST_USER_PREFIX)) {
    failures.push(`public-boundary violation: contains local "${HOST_USER_PREFIX}" path`)
  }
  const supplierHit = text.match(SUPPLIER_MATCHER)
  if (supplierHit) {
    failures.push(`public-boundary violation: contains supplier term "${supplierHit[0]}"`)
  }
  const infraHit = text.match(PRIVATE_OPS_INFRA_RE)
  if (infraHit) {
    failures.push(`public-boundary violation: contains private ops/infra reference "${infraHit[0]}"`)
  }
  if (APPLE_SIGNING_RE.test(text)) {
    failures.push('public-boundary violation: contains hardcoded Apple signing identity / Team ID')
  }
  const kcHit = text.match(KEYCHAIN_SERVICE_RE)
  if (kcHit) {
    failures.push(`public-boundary violation: contains production Keychain service name "${kcHit[0]}"`)
  }
  const costHit = text.match(COMMERCIAL_COST_RE)
  if (costHit) {
    failures.push(`public-boundary violation: contains internal ops/cost/channel term "${costHit[0]}"`)
  }
  return failures
}

export function validatePrBody(body, { contractChanged = false } = {}) {
  const failures = []
  const text = String(body || '')

  if (!text.trim()) {
    return { ok: false, failures: ['PR body is empty'] }
  }

  const lines = text.split('\n')
  for (const heading of REQUIRED_HEADINGS) {
    if (!lines.some((line) => line.trim() === heading)) {
      failures.push(`missing required heading: ${heading}`)
    }
  }

  for (const pat of PLACEHOLDER_PATTERNS) {
    const match = text.match(pat)
    if (match) {
      failures.push(`unreplaced template placeholder found: ${match[0]}`)
    }
  }

  failures.push(...checkPublicBoundary(text))

  const filesSection = extractSection(text, '## Files')
  const touchesContract =
    contractChanged ||
    filesSection.includes('modelcontracts/contracts.json') ||
    filesSection.includes('docs/model-governance/specs/')

  if (touchesContract) {
    const docsSection = extractSection(text, '## Documentation impact')
    const zhOk =
      docsSection.includes('受影响页面') &&
      docsSection.includes('关联文档') &&
      docsSection.includes('当前状态') &&
      docsSection.includes('发布验收条件')
    const enOk =
      /affected pages/i.test(docsSection) &&
      /linked docs/i.test(docsSection) &&
      /status/i.test(docsSection) &&
      /release verification/i.test(docsSection)
    if (!zhOk && !enOk) {
      failures.push(
        'contract/docs PR must list cross-repo tracking subfields in "## Documentation impact" (受影响页面 / 关联文档 / 当前状态 / 发布验收条件)',
      )
    }
  }

  return { ok: failures.length === 0, failures }
}

function main() {
  const argv = process.argv.slice(2)
  const fileIdx = argv.indexOf('--file')
  if (fileIdx === -1 || !argv[fileIdx + 1]) {
    console.error('usage: node scripts/ops/check-pr-body.mjs --file <path|-> [--contract-changed] [--boundary-only]')
    return 2
  }
  const target = argv[fileIdx + 1]
  const body = target === '-' ? readFileSync(0, 'utf8') : readFileSync(target, 'utf8')
  const boundaryOnly = argv.includes('--boundary-only')
  const failures = boundaryOnly
    ? checkPublicBoundary(body)
    : validatePrBody(body, { contractChanged: argv.includes('--contract-changed') }).failures
  if (failures.length > 0) {
    console.error(`pr body check: FAIL (${failures.length} issue(s))`)
    for (const f of failures) console.error(`  FAIL ${f}`)
    return 1
  }
  console.log(`pr body check: PASS${boundaryOnly ? ' (boundary-only)' : ''}`)
  return 0
}

if (process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url))) {
  process.exit(main())
}
