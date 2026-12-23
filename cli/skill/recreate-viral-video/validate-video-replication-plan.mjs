#!/usr/bin/env node
/**
 * validate_video_replication_plan.mjs
 *
 * Pre-generation zero-dependency validator for replicate-viral-video plans.
 * Enforces shot timing monotonicity, duration parity against the reference,
 * placeholder cleanliness, B-roll anti-lip-flap rules, forbidden claim isolation,
 * and keyframe QA checkpoint coverage.
 */

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const VALID_REF_KINDS = new Set(['inspiration', 'local-video', 'url'])
const VALID_RATIOS = new Set(['9:16', '16:9', '1:1', '4:5'])
const VALID_ROUTES = new Set(['talking-head', 'b-roll', 'motion-code', 'product-real'])
const UNRESOLVED_PLACEHOLDER_RE = /\{\{[^{}]+\}\}/
const PERSON_MENTION_RE = /\b(?:person|model|creator|host|woman|man|girl|boy|hand|actor|presenter)\b|人物|模特|主播|女生|男生|出镜/i
const NO_TALKING_GUARD_RE = /(?:\b(?:no\s+(?:talking|speaking|speech|lip|mouth)|silent|mouth\s+closed|without\s+speaking)\b|禁止张嘴|不张嘴|无口播|闭口|静音)/i
const NEGATION_RE = /(?:\b(?:no|not|never|avoid|forbid|forbidden|without|zero|do\s+not|don['’]t)\b|禁止|严禁|不得|不要|不出现|不含|切勿)/i

function isRecord(v) {
  return Boolean(v) && typeof v === 'object' && !Array.isArray(v)
}

function nonEmptyString(v) {
  return typeof v === 'string' && v.trim().length > 0
}

function escapeRegExp(v) {
  return v.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function makeProblem(code, at, message, fix) {
  return { code, at, message, fix }
}

/**
 * Validate a parsed video replication plan object.
 * @param {unknown} plan
 * @returns {{ ok: boolean; errors: Array<{ code: string; at: string; message: string; fix: string }>; warnings: Array<{ code: string; at: string; message: string; fix: string }> }}
 */
export function validateVideoReplicationPlan(plan) {
  const errors = []
  const warnings = []

  if (!isRecord(plan)) {
    return {
      ok: false,
      errors: [makeProblem('invalid-root', '(root)', 'plan must be a JSON object', 'Provide a JSON object matching schemas/video-replication-plan.schema.json.')],
      warnings,
    }
  }

  if (plan.schemaVersion !== 1) {
    errors.push(makeProblem('invalid-schema-version', 'schemaVersion', `schemaVersion must be 1, got ${JSON.stringify(plan.schemaVersion)}`, 'Set "schemaVersion": 1.'))
  }

  // Source validation
  const src = plan.source
  let refDuration = null
  if (!isRecord(src)) {
    errors.push(makeProblem('missing-source', 'source', 'source metadata is required', 'Add "source": { "referenceKind": "local-video", "durationSec": 15, "aspectRatio": "9:16" }.'))
  } else {
    if (!VALID_REF_KINDS.has(src.referenceKind)) {
      errors.push(makeProblem('invalid-reference-kind', 'source.referenceKind', `invalid referenceKind ${JSON.stringify(src.referenceKind)}`, 'Use one of: inspiration, local-video, url.'))
    }
    if (typeof src.durationSec !== 'number' || !Number.isFinite(src.durationSec) || src.durationSec <= 0) {
      errors.push(makeProblem('invalid-duration', 'source.durationSec', 'source.durationSec must be a positive number', 'Measure exact reference seconds via video_process(media_metadata).'))
    } else {
      refDuration = src.durationSec
    }
    if (!VALID_RATIOS.has(src.aspectRatio)) {
      errors.push(makeProblem('invalid-aspect-ratio', 'source.aspectRatio', `unsupported aspectRatio ${JSON.stringify(src.aspectRatio)}`, 'Use one of: 9:16, 16:9, 1:1, 4:5.'))
    }
  }

  // Target product validation
  const prod = plan.targetProduct
  const forbiddenClaims = []
  if (!isRecord(prod)) {
    errors.push(makeProblem('missing-target-product', 'targetProduct', 'targetProduct object is required', 'Add "targetProduct" grounded from products_get or confirmed user facts.'))
  } else {
    if (!nonEmptyString(prod.name)) {
      errors.push(makeProblem('missing-product-name', 'targetProduct.name', 'targetProduct.name must be non-empty', 'Set targetProduct.name to the verified product name.'))
    }
    if (!Array.isArray(prod.confirmedFacts)) {
      errors.push(makeProblem('missing-confirmed-facts', 'targetProduct.confirmedFacts', 'targetProduct.confirmedFacts must be an array', 'Provide an array of verified facts (may be empty if user supplied none yet).'))
    }
    if (!Array.isArray(prod.forbiddenClaims)) {
      errors.push(makeProblem('missing-forbidden-claims', 'targetProduct.forbiddenClaims', 'targetProduct.forbiddenClaims must be an array', 'Provide forbiddenClaims array listing source brand or unverified claim terms to isolate.'))
    } else {
      for (const term of prod.forbiddenClaims) {
        if (nonEmptyString(term)) forbiddenClaims.push(term.trim())
      }
    }
  }

  // Shots validation
  const shots = plan.shots
  let totalEndSec = 0
  if (!Array.isArray(shots) || shots.length === 0) {
    errors.push(makeProblem('missing-shots', 'shots', 'shots must be a non-empty array', 'Add at least one shot entry with id, startSec, endSec, route, and prompt.'))
  } else {
    const seenIds = new Set()
    let prevEnd = 0
    for (let i = 0; i < shots.length; i += 1) {
      const s = shots[i]
      const at = `shots[${i}]`
      if (!isRecord(s)) {
        errors.push(makeProblem('invalid-shot', at, 'shot entry must be an object', 'Replace with a valid shot object.'))
        continue
      }
      if (!nonEmptyString(s.id)) {
        errors.push(makeProblem('missing-shot-id', `${at}.id`, 'shot id must be non-empty', 'Set a unique id such as "shot-01".'))
      } else if (seenIds.has(s.id)) {
        errors.push(makeProblem('duplicate-shot-id', `${at}.id`, `duplicate shot id "${s.id}"`, 'Give every shot a unique id.'))
      } else {
        seenIds.add(s.id)
      }

      const startValid = typeof s.startSec === 'number' && Number.isFinite(s.startSec) && s.startSec >= 0
      const endValid = typeof s.endSec === 'number' && Number.isFinite(s.endSec) && s.endSec > 0
      if (!startValid || !endValid || s.endSec <= s.startSec) {
        errors.push(makeProblem('invalid-shot-timing', at, 'startSec >= 0 and endSec > startSec are required', 'Use measured timestamps with endSec > startSec.'))
      } else {
        if (s.startSec < prevEnd - 1e-6) {
          errors.push(makeProblem('overlapping-shot-timing', `${at}.startSec`, `shot starts at ${s.startSec}s before previous shot ended at ${prevEnd}s`, 'Keep shot timestamps monotonic and non-overlapping.'))
        }
        prevEnd = s.endSec
        totalEndSec = Math.max(totalEndSec, s.endSec)
      }

      if (!VALID_ROUTES.has(s.route)) {
        errors.push(makeProblem('invalid-shot-route', `${at}.route`, `invalid route ${JSON.stringify(s.route)}`, 'Use one of: talking-head, b-roll, motion-code, product-real.'))
      }

      const promptText = typeof s.prompt === 'string' ? s.prompt : ''
      const speechText = typeof s.speechText === 'string' ? s.speechText : ''
      if (s.route !== 'product-real' && !nonEmptyString(promptText)) {
        errors.push(makeProblem('missing-shot-prompt', `${at}.prompt`, `${s.route || 'generated'} shot requires a non-empty prompt`, 'Write the generation or scene prompt for this shot.'))
      }

      if (UNRESOLVED_PLACEHOLDER_RE.test(promptText) || UNRESOLVED_PLACEHOLDER_RE.test(speechText)) {
        errors.push(makeProblem('unresolved-placeholder', at, 'shot contains unresolved {{...}} template placeholder', 'Replace all {{...}} placeholders with concrete target copy or visual direction.'))
      }

      if (s.route === 'b-roll') {
        if (nonEmptyString(speechText)) {
          errors.push(makeProblem('broll-speech-conflict', `${at}.speechText`, 'b-roll shots must not carry on-camera speechText', 'Move dialogue to a talking-head shot or use global narration track instead of shot speechText.'))
        }
        if (PERSON_MENTION_RE.test(promptText) && s.forbidMouthMovement !== true && !NO_TALKING_GUARD_RE.test(promptText)) {
          errors.push(makeProblem('broll-missing-no-talk-guard', `${at}.prompt`, 'b-roll prompt depicting a person must explicitly forbid mouth movement/speaking', 'Set forbidMouthMovement: true and state no talking/mouth closed in prompt.'))
        }
      }

      if (s.route === 'talking-head' && !nonEmptyString(speechText)) {
        errors.push(makeProblem('talking-head-missing-speech', `${at}.speechText`, 'talking-head shot requires non-empty speechText for word-level alignment', 'Populate speechText with the exact spoken lines for this segment.'))
      }

      // Check forbidden claims leak outside explicit negation clauses
      for (const claim of forbiddenClaims) {
        const re = new RegExp(escapeRegExp(claim), 'i')
        for (const [field, text] of [['prompt', promptText], ['speechText', speechText]]) {
          if (!text) continue
          const clauses = text.split(/[.\n;。；!！?？]+/)
          for (const clause of clauses) {
            if (re.test(clause) && !NEGATION_RE.test(clause)) {
              errors.push(makeProblem('forbidden-claim-leak', `${at}.${field}`, `forbidden claim "${claim}" leaked in non-negative clause`, `Remove "${claim}" or restrict it to an explicit prohibition clause.`))
              break
            }
          }
        }
      }
    }
  }

  // Duration parity check unless overridden
  if (refDuration !== null && totalEndSec > 0) {
    const ratio = totalEndSec / refDuration
    if ((ratio > 1.15 || ratio < 0.85) && src?.lengthOverrideConfirmed !== true) {
      errors.push(makeProblem(
        'duration-drift-exceeded',
        'shots',
        `total planned duration (${totalEndSec.toFixed(2)}s) drifts >15% from reference (${refDuration.toFixed(2)}s)`,
        'Align shot durations within +-15% of reference, or set source.lengthOverrideConfirmed: true after user approval.',
      ))
    }
  }

  // QA checkpoints validation
  const cps = plan.qaCheckpointsSec
  if (!Array.isArray(cps) || cps.length < 3) {
    errors.push(makeProblem('insufficient-qa-checkpoints', 'qaCheckpointsSec', 'at least 3 qaCheckpointsSec timestamps are required for dual-frame comparison', 'Provide 3–6 checkpoint seconds covering hook, mid-body, and CTA.'))
  } else {
    const ceiling = totalEndSec > 0 ? totalEndSec : (refDuration ?? Infinity)
    for (let i = 0; i < cps.length; i += 1) {
      const t = cps[i]
      if (typeof t !== 'number' || !Number.isFinite(t) || t < 0 || t > ceiling + 1e-6) {
        errors.push(makeProblem('invalid-qa-checkpoint', `qaCheckpointsSec[${i}]`, `checkpoint ${JSON.stringify(t)} must be within [0, ${ceiling}]`, 'Set checkpoint seconds inside the planned video duration.'))
      }
    }
  }

  return { ok: errors.length === 0, errors, warnings }
}

function parseCliArgs(argv) {
  let planPath = ''
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--plan' && argv[i + 1]) {
      planPath = argv[++i]
    } else if (argv[i].startsWith('--plan=')) {
      planPath = argv[i].slice('--plan='.length)
    }
  }
  return { planPath }
}

if (process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url))) {
  const { planPath } = parseCliArgs(process.argv.slice(2))
  if (!planPath) {
    console.error(JSON.stringify({ ok: false, errors: [makeProblem('missing-arg', '--plan', '--plan <path> is required', 'Pass --plan <work_dir>/video-replication-plan.json.')], warnings: [] }))
    process.exit(1)
  }
  try {
    const parsed = JSON.parse(readFileSync(resolve(process.cwd(), planPath), 'utf8'))
    const result = validateVideoReplicationPlan(parsed)
    console.log(JSON.stringify(result, null, 2))
    process.exit(result.ok ? 0 : 1)
  } catch (err) {
    console.error(JSON.stringify({ ok: false, errors: [makeProblem('unreadable-plan', planPath, err instanceof Error ? err.message : String(err), 'Verify the plan file exists and is valid JSON.')], warnings: [] }))
    process.exit(1)
  }
}
