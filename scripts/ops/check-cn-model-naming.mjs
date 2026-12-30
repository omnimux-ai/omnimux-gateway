#!/usr/bin/env node
// Validates the CN Om model-naming compliance catalog, ensures frontend/backend
// mirror parity, and verifies every model in modelcontracts/contracts.json is
// classified as either preserved (domestic/neutral) or mapped to an Om alias
// and om-*-cn wire key free of forbidden overseas brand tokens.
//
// Usage:
//   node scripts/ops/check-cn-model-naming.mjs
//
// Exit 0 clean, 1 findings.

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const REPO_ROOT = resolve(fileURLToPath(new URL('../..', import.meta.url)))
const WIRE_KEY_RE = /^om-[a-z0-9.-]+-cn$/

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function canonicalJson(value) {
  if (value === null || typeof value !== 'object') return JSON.stringify(value)
  if (Array.isArray(value)) return `[${value.map(canonicalJson).join(',')}]`
  const keys = Object.keys(value).sort()
  return `{${keys.map((k) => `${JSON.stringify(k)}:${canonicalJson(value[k])}`).join(',')}}`
}

function findForbiddenTerm(text, forbiddenTerms) {
  for (const term of forbiddenTerms) {
    const pattern = new RegExp(`(?<![a-z0-9])${escapeRegExp(term)}(?![a-z0-9])`, 'i')
    if (pattern.test(text)) return term
  }
  return null
}

export function validateCnModelCatalog({ catalog, mirrorCatalog, contracts }) {
  const errors = []
  if (!catalog || typeof catalog !== 'object') {
    return ['catalog must be a JSON object']
  }
  if (mirrorCatalog && canonicalJson(catalog) !== canonicalJson(mirrorCatalog)) {
    errors.push(
      'web/src/lib/cn-model-compliance.json differs from common/cn_model_compliance.json; sync both files'
    )
  }

  const forbidden = Array.isArray(catalog.forbidden_display_terms)
    ? catalog.forbidden_display_terms.map((t) => String(t).trim()).filter(Boolean)
    : []
  if (forbidden.length === 0) {
    errors.push('forbidden_display_terms must be non-empty')
  }

  const hostSuffixes = Array.isArray(catalog.default_cn_host_suffixes)
    ? catalog.default_cn_host_suffixes.map((h) => String(h).trim().toLowerCase()).filter(Boolean)
    : []
  if (
    hostSuffixes.length === 0 ||
    hostSuffixes.some((h) => !/^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$/.test(h) || !h.includes('.'))
  ) {
    errors.push('default_cn_host_suffixes must contain at least one valid domain suffix')
  }

  const preserved = Array.isArray(catalog.preserved_prefixes)
    ? catalog.preserved_prefixes.map((p) => String(p).trim().toLowerCase()).filter(Boolean)
    : []

  const models = Array.isArray(catalog.models) ? catalog.models : []
  const seenKeys = new Map()
  const seenWires = new Map()
  const mappedIds = new Set()

  for (const entry of models) {
    const cid = String(entry?.canonical_id ?? '').trim()
    const disp = String(entry?.display_name ?? '').trim()
    const wire = String(entry?.wire_id ?? '').trim()
    const aliases = Array.isArray(entry?.aliases) ? entry.aliases : []
    if (!cid) {
      errors.push('model entry missing canonical_id')
      continue
    }
    if (!disp.startsWith('Om ')) {
      errors.push(`${cid}: display_name "${disp}" must start with "Om "`)
    }
    const badDisp = findForbiddenTerm(disp, forbidden)
    if (badDisp) {
      errors.push(`${cid}: display_name "${disp}" contains forbidden term "${badDisp}"`)
    }
    if (!WIRE_KEY_RE.test(wire)) {
      errors.push(`${cid}: wire_id "${wire}" must match ${WIRE_KEY_RE}`)
    }
    const badWire = findForbiddenTerm(wire, forbidden)
    if (badWire) {
      errors.push(`${cid}: wire_id "${wire}" contains forbidden term "${badWire}"`)
    }
    if (seenWires.has(wire)) {
      errors.push(`${cid}: duplicate wire_id "${wire}" (already used by ${seenWires.get(wire)})`)
    } else {
      seenWires.set(wire, cid)
    }

    for (const k of [cid, ...aliases]) {
      const lk = String(k).trim().toLowerCase()
      if (!lk) continue
      if (seenKeys.has(lk)) {
        errors.push(`${cid}: duplicate model/alias key "${lk}" (already used by ${seenKeys.get(lk)})`)
      } else {
        seenKeys.set(lk, cid)
      }
      mappedIds.add(lk)
    }
  }

  for (const [wire, cid] of seenWires.entries()) {
    if (seenKeys.has(wire)) {
      errors.push(`${cid}: wire_id "${wire}" collides with canonical_id/alias of ${seenKeys.get(wire)}`)
    }
  }

  const contractModels = contracts?.models && typeof contracts.models === 'object'
    ? Object.keys(contracts.models).sort()
    : []
  for (const id of contractModels) {
    const lower = id.toLowerCase()
    if (mappedIds.has(lower)) continue
    if (preserved.some((prefix) => lower === prefix || lower.startsWith(prefix))) continue
    errors.push(
      `unclassified contract model "${id}": add to preserved_prefixes (if domestic/neutral) or models[] with Om display_name and om-*-cn wire_id`
    )
  }

  return errors
}

function main() {
  const catalog = JSON.parse(readFileSync(resolve(REPO_ROOT, 'common/cn_model_compliance.json'), 'utf8'))
  const mirrorCatalog = JSON.parse(readFileSync(resolve(REPO_ROOT, 'web/src/lib/cn-model-compliance.json'), 'utf8'))
  const contracts = JSON.parse(readFileSync(resolve(REPO_ROOT, 'modelcontracts/contracts.json'), 'utf8'))

  const errors = validateCnModelCatalog({ catalog, mirrorCatalog, contracts })
  if (errors.length > 0) {
    console.error(`cn-model-naming gate: ${errors.length} error(s)`)
    for (const err of errors) console.error(`  - ${err}`)
    process.exit(1)
  }
  console.log(
    `cn-model-naming gate: ${catalog.models.length} overseas mappings and ${Object.keys(contracts.models).length} contract models verified`
  )
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main()
}
