#!/usr/bin/env node
/**
 * Model spec public-boundary and repo-source hygiene gate.
 *
 * Complements `check-spec-traceability.mjs` and `check-supplier-names.mjs`:
 * - `check-supplier-names.mjs` scans `modelcontracts/contracts.json` (which strips
 *   authoring fields like `routing`, `sources`, and `notes`).
 * - `check-spec-traceability.mjs` checks that numeric limits have `sources[]`,
 *   without checking whether `repo:` paths exist or whether quotes match verbatim.
 *
 * This gate inspects `docs/model-governance/specs/*.json` directly with two layers:
 * 1. Global ratchet: legacy backlog counts (`BASELINE_CEILINGS`) may shrink but never grow.
 * 2. Changed-spec gate: any spec added or modified relative to `--base` / `origin/main`
 *    (or dirty in the working tree) must have zero blocking hygiene violations.
 *
 * Usage:
 *   node scripts/ops/check-spec-hygiene.mjs [--strict] [--base <ref>] [--changed]
 *     [--specs-dir <dir>] [--root <dir>]
 */
import { execFileSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'

export const BASELINE_CEILINGS = Object.freeze({
  routingBlocks: 0,
  privateTermsSpecs: 0,
  danglingRepoSources: 0,
  repoQuoteMismatches: 0,
  undisclosedMvpRestrictions: 0,
})

const EXTRA_SUPPLIER_TERMS = ['tikhub', 'geelark']
const ALL_SUPPLIERS = [...SUPPLIER_TERMS, ...EXTRA_SUPPLIER_TERMS]
const PRIVATE_TERM_MATCHER = new RegExp(
  [
    ...ALL_SUPPLIERS.map((term) => term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')),
    '\\bops\\b',
    '"channel_id"\\s*:',
    '"channel_name"\\s*:',
    'docs/ops/',
    '\\.reports/',
    '/Users/',
    '个人中转',
    '优选中转',
    '大厂直供',
    '渠道\\s*\\d+',
    '\\btype\\s+\\d+',
    '网关透传渠道-',
    'social-models-zh\\.md',
  ].join('|'),
  'i',
)

const GROUP_COUPLING_MATCHER = /economy|GroupRatio|discount|折/i
const MVP_PHASE_CROP_MATCHER = /\bMVP\b|一期|二期|phase\s*(?:1|2|one|two)\b|text-to-image\s+only|仅(?:支持)?文生图/i

function scrubRegisteredCodeRefs(rawText) {
  return rawText
    .replaceAll(
      /"profile"\s*:\s*"(?:apimart_video|autodl_h3_video|fal_h3_video|fal_h3_lip_sync|happywan_openai_video|kling45_openai_video|muse20_openai_video|openai_video|volc_mediakit_video)"/g,
      '"profile": "<registered>"',
    )
    .replaceAll(
      /repo:(?:relay\/channel\/task\/apimart|plugins\/tasks\/autodl|plugins\/tasks\/sora|modelcontracts)\/[^\s"]+/g,
      'repo:<code-path>',
    )
}

function resolveContainedRepoFile(rootDir, repoRelativePath) {
  if (!repoRelativePath || repoRelativePath.startsWith('/') || repoRelativePath.includes('\\')) {
    return null
  }
  const normalized = repoRelativePath.replace(/^\.\//, '')
  const parts = normalized.split('/')
  if (parts.some((p) => !p || p === '.' || p === '..')) {
    return null
  }
  const abs = resolve(rootDir, normalized)
  const rel = relative(rootDir, abs)
  if (!rel || rel.startsWith(`..${sep}`) || rel === '..') {
    return null
  }
  return abs
}

export function inspectSpecText({ fileName, rawText, rootDir }) {
  const spec = JSON.parse(rawText)
  const blocking = []
  const advisory = []

  if (Object.hasOwn(spec, 'routing')) {
    blocking.push({ kind: 'routing_block', fileName, detail: 'top-level "routing" block must stay out of public specs' })
  }

  const scrubbed = scrubRegisteredCodeRefs(rawText)
  const privateMatch = scrubbed.match(PRIVATE_TERM_MATCHER)
  if (privateMatch) {
    blocking.push({
      kind: 'private_terms',
      fileName,
      detail: `contains non-public/reseller term ${JSON.stringify(privateMatch[0])}`,
    })
  }

  const sources = Array.isArray(spec.sources) ? spec.sources : []
  for (const source of sources) {
    const url = typeof source?.url === 'string' ? source.url : ''
    if (!url.startsWith('repo:')) continue
    const repoPath = url.slice('repo:'.length)
    const target = resolveContainedRepoFile(rootDir, repoPath)
    if (!target || !existsSync(target) || !statSync(target).isFile()) {
      blocking.push({
        kind: 'dangling_repo_source',
        fileName,
        detail: `missing repo source target ${url}`,
      })
      continue
    }
    const quote = typeof source?.quote === 'string' ? source.quote : ''
    if (quote) {
      const targetContent = readFileSync(target, 'utf8')
      if (!targetContent.includes(quote)) {
        blocking.push({
          kind: 'repo_quote_mismatch',
          fileName,
          detail: `quote not found verbatim in ${url}`,
        })
      }
    }
  }

  const operations = Array.isArray(spec.operations) ? spec.operations : []
  const unknownsText = Array.isArray(spec.unknowns)
    ? spec.unknowns.filter((v) => typeof v === 'string').join('\n')
    : ''
  if (
    spec.family === 'llm' &&
    operations.includes('deep_thinking') &&
    !spec.reasoning_efforts &&
    !/reasoning_effort/i.test(unknownsText)
  ) {
    advisory.push({
      kind: 'llm_thinking_missing_efforts',
      fileName,
      detail: 'family "llm" declares deep_thinking without reasoning_efforts',
    })
  }

  const billingNotes = spec.billing?.notes
  if (billingNotes && typeof billingNotes === 'object') {
    const notesText = Object.values(billingNotes).filter((v) => typeof v === 'string').join('\n')
    const groupMatch = notesText.match(GROUP_COUPLING_MATCHER)
    if (groupMatch) {
      advisory.push({
        kind: 'billing_notes_group_coupling',
        fileName,
        detail: `billing.notes references mutable group/discount term ${JSON.stringify(groupMatch[0])}`,
      })
    }
  }

  if (spec.status !== 'retired') {
    const authorialText = [
      spec.capability,
      spec.notes,
      ...(Array.isArray(spec.unknowns) ? spec.unknowns : []),
      spec.reference_images?.source_claim,
      spec.reference_videos?.source_claim,
      spec.reference_audios?.source_claim,
      ...sources
        .filter((s) => typeof s?.url === 'string' && s.url.startsWith('repo:'))
        .flatMap((s) => [s.claim, s.quote]),
    ]
      .filter((v) => typeof v === 'string')
      .join('\n')

    const mvpMatch = authorialText.match(MVP_PHASE_CROP_MATCHER)
    const hasOfficialHttpSource = sources.some(
      (s) => typeof s?.url === 'string' && /^https?:\/\//.test(s.url),
    )
    const isSelfCitedImageT2IOnly =
      spec.family === 'image' &&
      !hasOfficialHttpSource &&
      (spec.reference_images?.max === 0 ||
        (operations.length > 0 && operations.every((op) => op === 'text_to_image')))

    if (mvpMatch || isSelfCitedImageT2IOnly) {
      const triggerReason = mvpMatch
        ? `MVP/phased restriction (${JSON.stringify(mvpMatch[0])})`
        : 'repo-only image text-to-image/zero-reference restriction'
      if (spec.status === 'documented') {
        blocking.push({
          kind: 'undisclosed_mvp_restriction',
          fileName,
          detail: `${triggerReason} must not keep status="documented" (use "partial")`,
        })
      }
      if (spec.basis !== 'line_restricted') {
        blocking.push({
          kind: 'undisclosed_mvp_restriction',
          fileName,
          detail: `${triggerReason} must declare basis="line_restricted"`,
        })
      }
      if (typeof spec.service_notes !== 'string' || spec.service_notes.trim() === '') {
        blocking.push({
          kind: 'undisclosed_mvp_restriction',
          fileName,
          detail: `${triggerReason} must declare non-empty customer-facing service_notes`,
        })
      }
    }
  }

  return { fileName, blocking, advisory }
}

export function evaluateSpecHygiene({
  specsDir,
  rootDir,
  changedFiles = null,
  ceilings = BASELINE_CEILINGS,
  strict = false,
}) {
  const effectiveCeilings = { ...BASELINE_CEILINGS, ...ceilings }
  const files = readdirSync(specsDir)
    .filter((name) => name.endsWith('.json'))
    .sort()

  const counts = {
    specs: files.length,
    routingBlocks: 0,
    privateTermsSpecs: 0,
    danglingRepoSources: 0,
    repoQuoteMismatches: 0,
    undisclosedMvpRestrictions: 0,
    llmThinkingMissingEfforts: 0,
    billingNotesGroupCoupling: 0,
  }

  const results = []
  for (const fileName of files) {
    const rawText = readFileSync(join(specsDir, fileName), 'utf8')
    const item = inspectSpecText({ fileName, rawText, rootDir })
    results.push(item)

    const kinds = new Set(item.blocking.map((f) => f.kind))
    if (kinds.has('routing_block')) counts.routingBlocks += 1
    if (kinds.has('private_terms')) counts.privateTermsSpecs += 1
    if (kinds.has('undisclosed_mvp_restriction')) counts.undisclosedMvpRestrictions += 1
    for (const f of item.blocking) {
      if (f.kind === 'dangling_repo_source') counts.danglingRepoSources += 1
      if (f.kind === 'repo_quote_mismatch') counts.repoQuoteMismatches += 1
    }
    for (const f of item.advisory) {
      if (f.kind === 'llm_thinking_missing_efforts') counts.llmThinkingMissingEfforts += 1
      if (f.kind === 'billing_notes_group_coupling') counts.billingNotesGroupCoupling += 1
    }
  }

  const failures = []
  const ratchetChecks = [
    ['routingBlocks', effectiveCeilings.routingBlocks, 'specs with routing block'],
    ['privateTermsSpecs', effectiveCeilings.privateTermsSpecs, 'specs with non-public/reseller terms'],
    ['danglingRepoSources', effectiveCeilings.danglingRepoSources, 'dangling repo: sources'],
    ['repoQuoteMismatches', effectiveCeilings.repoQuoteMismatches, 'repo: quote mismatches'],
    [
      'undisclosedMvpRestrictions',
      effectiveCeilings.undisclosedMvpRestrictions,
      'specs with undisclosed MVP/phased restrictions',
    ],
  ]
  for (const [key, ceiling, label] of ratchetChecks) {
    if (counts[key] > ceiling) {
      failures.push(`ratchet exceeded for ${label}: observed ${counts[key]} > baseline ceiling ${ceiling}`)
    }
  }

  if (changedFiles && changedFiles.size > 0) {
    for (const item of results) {
      if (!changedFiles.has(item.fileName)) continue
      for (const finding of item.blocking) {
        failures.push(`changed spec ${item.fileName}: [${finding.kind}] ${finding.detail}`)
      }
      if (strict) {
        for (const finding of item.advisory) {
          failures.push(`changed spec ${item.fileName} (--strict): [${finding.kind}] ${finding.detail}`)
        }
      }
    }
  } else if (strict) {
    for (const item of results) {
      for (const finding of item.blocking) {
        failures.push(`spec ${item.fileName} (--strict): [${finding.kind}] ${finding.detail}`)
      }
      for (const finding of item.advisory) {
        failures.push(`spec ${item.fileName} (--strict): [${finding.kind}] ${finding.detail}`)
      }
    }
  }

  const advisories = results.flatMap((item) => item.advisory)
  return { ok: failures.length === 0, counts, failures, advisories }
}

function detectChangedSpecs(rootDir, baseRef) {
  const candidates = new Set()
  const runGit = (args) =>
    execFileSync('git', ['--no-optional-locks', ...args], {
      cwd: rootDir,
      encoding: 'utf8',
      env: { ...process.env, GIT_OPTIONAL_LOCKS: '0' },
      stdio: ['ignore', 'pipe', 'ignore'],
    })

  try {
    runGit(['rev-parse', '--is-inside-work-tree'])
  } catch {
    return null
  }

  const refs = baseRef ? [baseRef] : ['origin/main', 'main']
  for (const ref of refs) {
    try {
      runGit(['rev-parse', '--verify', ref])
      const committed = runGit(['diff', '--name-only', `${ref}...HEAD`, '--', 'docs/model-governance/specs/'])
      for (const line of committed.split('\n')) {
        const trimmed = line.trim()
        if (trimmed.endsWith('.json')) candidates.add(trimmed.split('/').pop())
      }
      break
    } catch {
      // Shallow clone or ref missing: fall through to working-tree diff only.
    }
  }

  try {
    const working = runGit(['status', '--porcelain', '--', 'docs/model-governance/specs/'])
    for (const line of working.split('\n')) {
      const pathPart = line.slice(3).trim().split(' -> ').pop()
      if (pathPart && pathPart.endsWith('.json')) candidates.add(pathPart.split('/').pop())
    }
  } catch {
    // Ignore git status failure outside normal worktrees.
  }

  return candidates
}

function parseCliArgs(argv) {
  const getVal = (flag) => {
    const idx = argv.indexOf(flag)
    return idx !== -1 && argv[idx + 1] ? argv[idx + 1] : null
  }
  const rootDir = resolve(getVal('--root') || resolve(dirname(fileURLToPath(import.meta.url)), '../..'))
  const specsDir = resolve(getVal('--specs-dir') || join(rootDir, 'docs/model-governance/specs'))
  return {
    rootDir,
    specsDir,
    baseRef: getVal('--base'),
    changedOnly: argv.includes('--changed'),
    strict: argv.includes('--strict'),
  }
}

function main() {
  const opts = parseCliArgs(process.argv.slice(2))
  const changedFiles = detectChangedSpecs(opts.rootDir, opts.baseRef)
  if (opts.changedOnly && (!changedFiles || changedFiles.size === 0)) {
    console.log('spec hygiene: no changed spec files detected.')
    return 0
  }
  const report = evaluateSpecHygiene({
    specsDir: opts.specsDir,
    rootDir: opts.rootDir,
    changedFiles,
    strict: opts.strict,
  })
  const c = report.counts
  console.log(
    `spec hygiene: ${c.specs} specs checked — ` +
      `routing=${c.routingBlocks}/${BASELINE_CEILINGS.routingBlocks}, ` +
      `privateTerms=${c.privateTermsSpecs}/${BASELINE_CEILINGS.privateTermsSpecs}, ` +
      `danglingRepo=${c.danglingRepoSources}/${BASELINE_CEILINGS.danglingRepoSources}, ` +
      `quoteMismatch=${c.repoQuoteMismatches}/${BASELINE_CEILINGS.repoQuoteMismatches}, ` +
      `undisclosedMvp=${c.undisclosedMvpRestrictions}/${BASELINE_CEILINGS.undisclosedMvpRestrictions}, ` +
      `advisory(llmThinking=${c.llmThinkingMissingEfforts}, billingGroupNotes=${c.billingNotesGroupCoupling})`,
  )
  if (report.advisories.length > 0 && changedFiles && changedFiles.size > 0) {
    for (const adv of report.advisories) {
      if (changedFiles.has(adv.fileName)) {
        console.log(`  WARN [${adv.kind}] ${adv.fileName}: ${adv.detail}`)
      }
    }
  }
  if (!report.ok) {
    console.error(`spec hygiene: FAIL (${report.failures.length} violation(s))`)
    for (const failure of report.failures) console.error(`  FAIL ${failure}`)
    return 1
  }
  console.log('spec hygiene: PASS')
  return 0
}

if (process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url))) {
  process.exit(main())
}
