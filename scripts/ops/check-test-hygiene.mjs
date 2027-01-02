#!/usr/bin/env node
/**
 * scripts/ops/check-test-hygiene.mjs
 *
 * High-certainty deterministic hygiene gate for incremental changes:
 *   1. Empty test bodies in added/modified Go, JS/TS, or Python test files.
 *   2. Newly added unreasoned bare test skip markers.
 *   3. Newly added unreasoned lint/type suppression comments (skipping generated files).
 *   4. Loosened ratchet ceilings (check-spec-hygiene BASELINE_CEILINGS and
 *      go-layer-deps-baseline.json entries lacking upstream-sync provenance).
 *
 * Usage:
 *   node scripts/ops/check-test-hygiene.mjs --staged
 *   node scripts/ops/check-test-hygiene.mjs --base <sha> --head <sha>
 */

import { spawnSync } from 'node:child_process'
import { existsSync, realpathSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const TEST_FILE_RE = /(?:_test\.go|\.(?:test|spec)\.(?:ts|tsx|js|jsx|mjs|cjs)|(?:^|\/)(?:test_[^/]+|[^/]+_test)\.py)$/i
const CODE_FILE_RE = /\.(?:go|ts|tsx|js|jsx|mjs|cjs|py)$/i
const GENERATED_HEADER_RE = /Code generated|DO NOT EDIT|automatically generated/i
const EMPTY_TREE_SHA = '4b825dc642cb6eb9a060e54bf8d69288fbee4904'

const SPEC_HYGIENE_PATH = 'scripts/ops/check-spec-hygiene.mjs'
const GO_LAYER_BASELINE_PATH = 'scripts/ops/go-layer-deps-baseline.json'

function isTestFile(filePath) {
  return TEST_FILE_RE.test(String(filePath || '').replaceAll('\\', '/'))
}

function isCodeFile(filePath) {
  return CODE_FILE_RE.test(String(filePath || '').replaceAll('\\', '/'))
}

export function isGeneratedFile(filePath, content = '') {
  const p = String(filePath || '').replaceAll('\\', '/')
  if (
    p === 'web/src/routeTree.gen.ts' ||
    p === 'modelcontracts/contracts.json' ||
    /\.gen\.tsx?$/.test(p) ||
    /\.pb\.go$/.test(p)
  ) {
    return true
  }
  const head = String(content || '').split(/\r?\n/).slice(0, 10).join('\n')
  return GENERATED_HEADER_RE.test(head)
}

function lineNumberAt(text, index) {
  let line = 1
  for (let i = 0; i < index; i += 1) {
    if (text.charCodeAt(i) === 10) line += 1
  }
  return line
}

function stripCLikeCommentsAndStrings(src, { allowBacktick = true } = {}) {
  let out = ''
  let i = 0
  while (i < src.length) {
    const ch = src[i]
    const next = src[i + 1]
    if (ch === '/' && next === '/') {
      while (i < src.length && src[i] !== '\n') i += 1
      continue
    }
    if (ch === '/' && next === '*') {
      const end = src.indexOf('*/', i + 2)
      i = end === -1 ? src.length : end + 2
      continue
    }
    if (ch === '"' || ch === "'" || (allowBacktick && ch === '`')) {
      const quote = ch
      i += 1
      while (i < src.length) {
        if (src[i] === '\\' && quote !== '`') {
          i += 2
          continue
        }
        if (src[i] === quote) {
          i += 1
          break
        }
        i += 1
      }
      out += '""'
      continue
    }
    out += ch
    i += 1
  }
  return out
}

function stripCLikeCommentsPreserveLines(src, { allowBacktick = true } = {}) {
  let out = ''
  let i = 0
  while (i < src.length) {
    const ch = src[i]
    const next = src[i + 1]
    if (ch === '/' && next === '/') {
      while (i < src.length && src[i] !== '\n') {
        out += ' '
        i += 1
      }
      continue
    }
    if (ch === '/' && next === '*') {
      const end = src.indexOf('*/', i + 2)
      const limit = end === -1 ? src.length : end + 2
      while (i < limit) {
        out += src[i] === '\n' ? '\n' : ' '
        i += 1
      }
      continue
    }
    if (ch === '"' || ch === "'" || (allowBacktick && ch === '`')) {
      const quote = ch
      out += ch
      i += 1
      while (i < src.length) {
        out += src[i]
        if (src[i] === '\\' && quote !== '`') {
          if (i + 1 < src.length) out += src[i + 1]
          i += 2
          continue
        }
        if (src[i] === quote) {
          i += 1
          break
        }
        i += 1
      }
      continue
    }
    out += ch
    i += 1
  }
  return out
}

function findBalancedBraceBody(text, openBraceIdx) {
  let depth = 0
  let i = openBraceIdx
  while (i < text.length) {
    const ch = text[i]
    const next = text[i + 1]
    if (ch === '/' && next === '/') {
      while (i < text.length && text[i] !== '\n') i += 1
      continue
    }
    if (ch === '/' && next === '*') {
      const end = text.indexOf('*/', i + 2)
      i = end === -1 ? text.length : end + 2
      continue
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      const quote = ch
      i += 1
      while (i < text.length) {
        if (text[i] === '\\' && quote !== '`') {
          i += 2
          continue
        }
        if (text[i] === quote) {
          i += 1
          break
        }
        i += 1
      }
      continue
    }
    if (ch === '{') depth += 1
    else if (ch === '}') {
      depth -= 1
      if (depth === 0) return text.slice(openBraceIdx + 1, i)
    }
    i += 1
  }
  return null
}

function isCLikeBodyEmpty(body) {
  return stripCLikeCommentsAndStrings(body, { allowBacktick: true }).trim() === ''
}

function findGoEmptyTests(filePath, content) {
  const violations = []
  const masked = stripCLikeCommentsPreserveLines(content, { allowBacktick: true })
  const patterns = [
    /func\s+(Test[A-Za-z0-9_]*)\s*\([^)]*\*testing\.T[^)]*\)\s*\{/g,
    /\.Run\s*\([^,\n]+,\s*func\s*\([^)]*\*testing\.T[^)]*\)\s*\{/g,
  ]
  for (const re of patterns) {
    for (const match of masked.matchAll(re)) {
      const openIdx = match.index + match[0].length - 1
      const body = findBalancedBraceBody(content, openIdx)
      if (body !== null && isCLikeBodyEmpty(body)) {
        const name = match[1] || 't.Run subtest'
        violations.push({
          file: filePath,
          line: lineNumberAt(content, match.index),
          rule: 'empty_test_body',
          detail: `Empty Go test body (${name})`,
          fix: 'Add meaningful assertions covering the expected contract, or delete the dead test placeholder.',
        })
      }
    }
  }
  return violations
}

function findJsEmptyTests(filePath, content) {
  const violations = []
  const masked = stripCLikeCommentsPreserveLines(content, { allowBacktick: true })
  const re = /(?:^|[\s;(])(test|it)(?:\.each\s*\([\s\S]*?\))?\s*\([^,\n]+,\s*(?:async\s*)?(?:\([^)]*\)\s*=>|function(?:\s+\w+)?\s*\([^)]*\))\s*\{/g
  for (const match of masked.matchAll(re)) {
    const openIdx = match.index + match[0].length - 1
    const body = findBalancedBraceBody(content, openIdx)
    if (body !== null && isCLikeBodyEmpty(body)) {
      violations.push({
        file: filePath,
        line: lineNumberAt(content, match.index + match[0].indexOf(match[1])),
        rule: 'empty_test_body',
        detail: `Empty JS/TS test body (${match[1]})`,
        fix: 'Add meaningful assertions verifying observable behavior, or delete the empty test case.',
      })
    }
  }
  return violations
}

function stripPythonTrailingComment(line) {
  let quote = ''
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i]
    if (quote) {
      if (ch === '\\') {
        i += 1
        continue
      }
      if (line.startsWith(quote, i)) {
        i += quote.length - 1
        quote = ''
      }
      continue
    }
    if (line.startsWith('"""', i) || line.startsWith("'''", i)) {
      quote = line.slice(i, i + 3)
      i += 2
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      continue
    }
    if (ch === '#') return line.slice(0, i)
  }
  return line
}

function isPythonBodyEmpty(rawBodyLines) {
  let inDocstring = ''
  let sawDocstring = false
  for (const raw of rawBodyLines) {
    const stripped = stripPythonTrailingComment(raw).trim()
    if (!stripped) continue
    if (inDocstring) {
      const end = stripped.indexOf(inDocstring)
      if (end !== -1) inDocstring = ''
      continue
    }
    if (!sawDocstring && (stripped.startsWith('"""') || stripped.startsWith("'''"))) {
      const delim = stripped.slice(0, 3)
      sawDocstring = true
      const rest = stripped.slice(3)
      if (!rest.includes(delim)) inDocstring = delim
      continue
    }
    if (stripped === 'pass' || stripped === '...') continue
    return false
  }
  return true
}

function findPythonEmptyTests(filePath, content) {
  const violations = []
  const lines = String(content || '').split(/\r?\n/)
  const defRe = /^([ \t]*)(?:async\s+)?def\s+(test_[A-Za-z0-9_]*)\s*\(.*\)\s*(?:->\s*[^:]+)?\s*:(.*)$/
  for (let i = 0; i < lines.length; i += 1) {
    const match = defRe.exec(lines[i])
    if (!match) continue
    const indent = match[1].length
    const name = match[2]
    const inlineBody = match[3]
    if (inlineBody && stripPythonTrailingComment(inlineBody).trim() !== '') {
      if (isPythonBodyEmpty([inlineBody])) {
        violations.push({
          file: filePath,
          line: i + 1,
          rule: 'empty_test_body',
          detail: `Empty Python test body (${name})`,
          fix: 'Add assertions covering the expected behavior, or delete the empty test function.',
        })
      }
      continue
    }
    const bodyLines = []
    for (let j = i + 1; j < lines.length; j += 1) {
      const cur = lines[j]
      if (cur.trim() === '' || cur.trim().startsWith('#')) {
        bodyLines.push(cur)
        continue
      }
      const curIndent = (cur.match(/^[ \t]*/) || [''])[0].length
      if (curIndent <= indent) break
      bodyLines.push(cur)
    }
    if (isPythonBodyEmpty(bodyLines)) {
      violations.push({
        file: filePath,
        line: i + 1,
        rule: 'empty_test_body',
        detail: `Empty Python test body (${name})`,
        fix: 'Add assertions covering the expected behavior, or delete the empty test function.',
      })
    }
  }
  return violations
}

export function findEmptyTests(filePath, content) {
  if (!isTestFile(filePath)) return []
  const p = String(filePath || '')
  if (p.endsWith('_test.go')) return findGoEmptyTests(filePath, content)
  if (p.endsWith('.py')) return findPythonEmptyTests(filePath, content)
  return findJsEmptyTests(filePath, content)
}

function splitLineCodeAndComments(line, isPython) {
  let code = ''
  const comments = []
  let quote = ''
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i]
    const next = line[i + 1]
    if (quote) {
      code += ch
      if (ch === '\\' && quote !== '`') {
        if (i + 1 < line.length) code += line[i + 1]
        i += 1
        continue
      }
      if (ch === quote) quote = ''
      continue
    }
    if (isPython) {
      if (ch === '"' || ch === "'") {
        quote = ch
        code += ch
        continue
      }
      if (ch === '#') {
        comments.push(line.slice(i))
        break
      }
      code += ch
      continue
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      quote = ch
      code += ch
      continue
    }
    if (ch === '/' && next === '/') {
      comments.push(line.slice(i))
      break
    }
    if (ch === '/' && next === '*') {
      const close = line.indexOf('*/', i + 2)
      if (close === -1) {
        comments.push(line.slice(i))
        break
      }
      comments.push(line.slice(i, close + 2))
      i = close + 1
      continue
    }
    code += ch
  }
  return { code, commentText: comments.join(' ') }
}

function stripCommentDelimiters(commentText) {
  return String(commentText || '')
    .replace(/\/\*|\*\/|\/\//g, ' ')
    .replace(/^\s*\*\s?/g, ' ')
    .replace(/\s+/g, '')
}

function hasReasonComment(rawLine, fileContent, lineNo) {
  const { commentText } = splitLineCodeAndComments(rawLine, false)
  if (stripCommentDelimiters(commentText).length >= 4) return true
  if (fileContent && lineNo >= 2) {
    const lines = fileContent.split(/\r?\n/)
    const prev = (lines[lineNo - 2] || '').trim()
    if (/^(?:\/\/|\/\*|\*)/.test(prev) && stripCommentDelimiters(prev).length >= 4) {
      return true
    }
  }
  return false
}

export function findBareSkipsInDiff(addedEntries, fileContents = new Map()) {
  const violations = []
  for (const { file, line, text } of addedEntries) {
    if (!isTestFile(file)) continue
    if (file.endsWith('_test.go')) {
      const { code } = splitLineCodeAndComments(text, false)
      if (/\b[A-Za-z_]\w*\.SkipNow\s*\(\s*\)|\b[A-Za-z_]\w*\.Skipf?\s*\(\s*(?:""|``)?\s*\)/.test(code)) {
        violations.push({
          file,
          line,
          rule: 'bare_skip',
          detail: `Unreasoned Go test skip: ${text.trim()}`,
          fix: 'Pass a concrete skip reason such as t.Skip("ffprobe not installed"), or fix the test so it runs.',
        })
      }
      continue
    }
    if (file.endsWith('.py')) {
      const { code } = splitLineCodeAndComments(text, true)
      const trimmed = code.trim()
      if (
        /^@(?:unittest|pytest\.mark)\.skip\s*(?:\(\s*(?:reason\s*=\s*)?(?:""|'')?\s*\))?$/.test(trimmed) ||
        /\bpytest\.skip\s*\(\s*(?:reason\s*=\s*)?(?:""|'')?\s*\)/.test(trimmed)
      ) {
        violations.push({
          file,
          line,
          rule: 'bare_skip',
          detail: `Unreasoned Python test skip: ${text.trim()}`,
          fix: 'Provide an explicit reason string (e.g., @unittest.skip("reason")) or remove the skip.',
        })
      }
      continue
    }
    const { code } = splitLineCodeAndComments(text, false)
    const codeNoStrings = stripCLikeCommentsAndStrings(code, { allowBacktick: true })
    if (/\b(?:it|test|describe)\.(?:skip|todo)\s*\(|\b(?:xit|xtest|xdescribe)\s*\(/.test(codeNoStrings)) {
      if (!hasReasonComment(text, fileContents.get(file) || '', line)) {
        violations.push({
          file,
          line,
          rule: 'bare_skip',
          detail: `Unreasoned JS/TS test skip: ${text.trim()}`,
          fix: 'Add a reason comment (>= 4 non-space chars) on the same or previous line, use skipIf(...) for env gates, or restore the test.',
        })
      }
    }
  }
  return violations
}

function checkCLikeSuppressionComment(commentText) {
  const nolintMatch = commentText.match(/\/\/\s*nolint\b([^\n]*)/)
  if (nolintMatch) {
    const rest = nolintMatch[1]
    const hasRule = /^:\s*[A-Za-z0-9_,-]+/.test(rest)
    const reasonMatch = rest.match(/\/\/\s*(.*)$/)
    const reasonLen = reasonMatch ? reasonMatch[1].replace(/\s+/g, '').length : 0
    if (!hasRule || reasonLen < 4) {
      return {
        detail: `Unreasoned nolint directive: ${commentText.trim().slice(0, 100)}`,
        fix: 'Specify the linter name and a reason (>= 4 non-space chars), e.g., //nolint:errcheck // best-effort cleanup.',
      }
    }
  }

  const disableMatch = commentText.match(/(?:eslint|oxlint)-disable(?:-next-line|-line)?\b([\s\S]*?)(?:\*\/|$)/)
  if (disableMatch) {
    const rest = disableMatch[1].trim()
    const sepIdx = rest.indexOf('--')
    if (sepIdx === -1) {
      return {
        detail: `Unreasoned lint disable comment: ${commentText.trim().slice(0, 100)}`,
        fix: 'List the specific rule and append "-- <reason>" (>= 4 non-space chars), or fix the lint finding.',
      }
    }
    const rulesPart = rest.slice(0, sepIdx).trim()
    const reasonPart = rest.slice(sepIdx + 2).replace(/\s+/g, '')
    if (!rulesPart || reasonPart.length < 4) {
      return {
        detail: `Incomplete lint disable comment: ${commentText.trim().slice(0, 100)}`,
        fix: 'List the specific rule and append "-- <reason>" (>= 4 non-space chars), or fix the lint finding.',
      }
    }
  }

  if (/\/\/\s*@ts-nocheck\b/.test(commentText)) {
    return {
      detail: 'Disallowed @ts-nocheck comment in non-generated file',
      fix: 'Remove @ts-nocheck and resolve the underlying TypeScript errors.',
    }
  }

  const tsDirMatch = commentText.match(/\/\/\s*(@ts-(?:ignore|expect-error))\b(.*)$/)
  if (tsDirMatch) {
    const reason = tsDirMatch[2].replace(/^\s*(?:--|:|-)?\s*/, '').replace(/\s+/g, '')
    if (reason.length < 4) {
      return {
        detail: `Unreasoned ${tsDirMatch[1]} comment`,
        fix: `Explain why ${tsDirMatch[1]} is required (>= 4 non-space chars), or fix the type error.`,
      }
    }
  }

  return null
}

function checkPythonSuppressionComment(commentText) {
  const noqaMatch = commentText.match(/#\s*noqa\b(.*)$/)
  if (noqaMatch) {
    const rest = noqaMatch[1].trim()
    if (!/^:\s*[A-Za-z]+\d*(?:\s*,\s*[A-Za-z]+\d*)*/.test(rest)) {
      return {
        detail: `Unreasoned noqa directive: ${commentText.trim().slice(0, 100)}`,
        fix: 'Specify explicit error code(s), e.g., # noqa: E402, or fix the lint finding.',
      }
    }
  }

  const typeIgnoreMatch = commentText.match(/#\s*type:\s*ignore\b(.*)$/)
  if (typeIgnoreMatch) {
    const rest = typeIgnoreMatch[1].trim()
    const hasBracketCode = /^\[\s*[A-Za-z0-9_.,\s-]+\s*\]/.test(rest)
    const hasReason = /(?:--|#|—)\s*\S/.test(rest) && rest.replace(/^.*?(?:--|#|—)/, '').replace(/\s+/g, '').length >= 4
    if (!hasBracketCode && !hasReason) {
      return {
        detail: `Unreasoned type: ignore directive: ${commentText.trim().slice(0, 100)}`,
        fix: 'Specify an error code (e.g., # type: ignore[arg-type]) or a reason (>= 4 non-space chars).',
      }
    }
  }

  return null
}

export function findUnreasonedSuppressionsInDiff(addedEntries, fileContents = new Map()) {
  const violations = []
  for (const { file, line, text } of addedEntries) {
    if (!isCodeFile(file)) continue
    if (isGeneratedFile(file, fileContents.get(file) || '')) continue
    const isPython = file.endsWith('.py')
    const { commentText } = splitLineCodeAndComments(text, isPython)
    if (!commentText) continue
    const hit = isPython
      ? checkPythonSuppressionComment(commentText)
      : checkCLikeSuppressionComment(commentText)
    if (hit) {
      violations.push({
        file,
        line,
        rule: 'unreasoned_suppression',
        detail: hit.detail,
        fix: hit.fix,
      })
    }
  }
  return violations
}

export function parseSpecHygieneCeilings(sourceText) {
  const match = String(sourceText || '').match(/export\s+const\s+BASELINE_CEILINGS\s*=\s*Object\.freeze\(\s*\{([\s\S]*?)\}\s*\)/)
  if (!match) return null
  const out = {}
  const body = stripCLikeCommentsPreserveLines(match[1], { allowBacktick: false })
  for (const entry of body.matchAll(/([A-Za-z_][A-Za-z0-9_]*)\s*:\s*(-?\d+)/g)) {
    out[entry[1]] = Number(entry[2])
  }
  return out
}

export function checkRatchetCeilings({ baseSpecText, targetSpecText, baseGoBaselineText, targetGoBaselineText }) {
  const violations = []

  if (baseSpecText != null) {
    const baseCeilings = parseSpecHygieneCeilings(baseSpecText)
    if (baseCeilings) {
      if (targetSpecText == null) {
        violations.push({
          file: SPEC_HYGIENE_PATH,
          line: 1,
          rule: 'ratchet_loosened',
          detail: `${SPEC_HYGIENE_PATH} was deleted while holding BASELINE_CEILINGS`,
          fix: 'Restore scripts/ops/check-spec-hygiene.mjs; ratchet files cannot be removed to bypass checks.',
        })
      } else {
        const targetCeilings = parseSpecHygieneCeilings(targetSpecText)
        if (!targetCeilings) {
          violations.push({
            file: SPEC_HYGIENE_PATH,
            line: 1,
            rule: 'ratchet_loosened',
            detail: 'Could not parse BASELINE_CEILINGS in target scripts/ops/check-spec-hygiene.mjs',
            fix: 'Preserve the Object.freeze({ ... }) integer ceiling map and only lower its values.',
          })
        } else {
          for (const [key, baseVal] of Object.entries(baseCeilings)) {
            if (!Object.hasOwn(targetCeilings, key)) {
              if (baseVal > 0) {
                violations.push({
                  file: SPEC_HYGIENE_PATH,
                  line: 1,
                  rule: 'ratchet_loosened',
                  detail: `BASELINE_CEILINGS.${key} (was ${baseVal}) was removed`,
                  fix: `Restore ${key}: ${baseVal} (or lower) and resolve violations instead of removing the ceiling.`,
                })
              }
              continue
            }
            if (targetCeilings[key] > baseVal) {
              violations.push({
                file: SPEC_HYGIENE_PATH,
                line: 1,
                rule: 'ratchet_loosened',
                detail: `BASELINE_CEILINGS.${key} increased from ${baseVal} to ${targetCeilings[key]}`,
                fix: `Keep ${key} <= ${baseVal} and fix the underlying spec hygiene violations.`,
              })
            }
          }
        }
      }
    }
  }

  if (baseGoBaselineText != null) {
    if (targetGoBaselineText == null) {
      violations.push({
        file: GO_LAYER_BASELINE_PATH,
        line: 1,
        rule: 'ratchet_loosened',
        detail: `${GO_LAYER_BASELINE_PATH} was deleted`,
        fix: 'Restore scripts/ops/go-layer-deps-baseline.json; remove only individual resolved entries.',
      })
    } else {
      let baseJson
      let targetJson
      try {
        baseJson = JSON.parse(baseGoBaselineText)
        targetJson = JSON.parse(targetGoBaselineText)
      } catch (err) {
        violations.push({
          file: GO_LAYER_BASELINE_PATH,
          line: 1,
          rule: 'ratchet_loosened',
          detail: `Invalid JSON in ${GO_LAYER_BASELINE_PATH}: ${err.message}`,
          fix: 'Fix the JSON syntax while preserving existing ratchet entries.',
        })
        return violations
      }
      const baseKeys = new Set(
        (Array.isArray(baseJson.entries) ? baseJson.entries : []).map((e) => `${e.source} -> ${e.target}`),
      )
      for (const entry of Array.isArray(targetJson.entries) ? targetJson.entries : []) {
        const key = `${entry.source} -> ${entry.target}`
        if (baseKeys.has(key)) continue
        const validUpstreamSync =
          entry.origin === 'upstream-sync' &&
          /^[0-9a-f]{7,40}$/i.test(String(entry.upstreamSyncCommit || '')) &&
          String(entry.reason || '').trim().length >= 8
        if (!validUpstreamSync) {
          violations.push({
            file: GO_LAYER_BASELINE_PATH,
            line: 1,
            rule: 'ratchet_loosened',
            detail: `New baseline edge added without upstream-sync provenance: ${key}`,
            fix: 'Refactor shared types/constants downward instead of expanding the baseline, or record origin="upstream-sync", upstreamSyncCommit (>=7 hex), and reason (>=8 chars).',
          })
        }
      }
    }
  }

  return violations
}

export function parseUnifiedDiffAddedLines(diffText) {
  const addedEntries = []
  const touchedFiles = new Set()
  let currentFile = ''
  let newLineNo = 0

  for (const rawLine of String(diffText || '').split('\n')) {
    if (rawLine.startsWith('diff --git ')) {
      const match = rawLine.match(/^diff --git a\/(.+?) b\/(.+)$/)
      currentFile = match ? match[2].replace(/^"|"$/g, '') : ''
      newLineNo = 0
      continue
    }
    if (rawLine.startsWith('@@ ')) {
      const match = rawLine.match(/\+(\d+)(?:,\d+)?/)
      newLineNo = match ? Number(match[1]) : 0
      continue
    }
    if (!currentFile || rawLine.startsWith('+++') || rawLine.startsWith('---')) continue
    if (rawLine.startsWith('+')) {
      touchedFiles.add(currentFile)
      addedEntries.push({ file: currentFile, line: newLineNo, text: rawLine.slice(1) })
      newLineNo += 1
    } else if (rawLine.startsWith(' ')) {
      newLineNo += 1
    }
  }
  return { addedEntries, touchedFiles }
}

function runGit(cwd, args) {
  return spawnSync('git', ['--no-optional-locks', '-c', 'core.quotepath=false', ...args], {
    cwd,
    encoding: 'utf8',
    env: { ...process.env, GIT_OPTIONAL_LOCKS: '0' },
    maxBuffer: 64 * 1024 * 1024,
  })
}

function readGitBlob(cwd, spec) {
  const res = runGit(cwd, ['show', spec])
  if (res.status !== 0) return null
  return res.stdout
}

export function runHygieneCheck({ cwd = process.cwd(), staged = false, base = '', head = '' } = {}) {
  const topRes = runGit(cwd, ['rev-parse', '--show-toplevel'])
  if (topRes.status !== 0) {
    throw new Error(`Not a git repository: ${cwd}`)
  }
  const repoRoot = topRes.stdout.trim()

  let baseRef = base
  let headRef = head
  let diffArgs
  let nameStatusArgs
  if (staged) {
    const headCheck = runGit(repoRoot, ['rev-parse', '--verify', 'HEAD^{commit}'])
    baseRef = headCheck.status === 0 ? headCheck.stdout.trim() : EMPTY_TREE_SHA
    headRef = ''
    diffArgs = ['diff', '--cached', '--no-color', '--no-ext-diff', '-U0', baseRef]
    nameStatusArgs = ['diff', '--cached', '--name-status', '--no-renames', baseRef]
  } else {
    if (!baseRef || !headRef) {
      throw new Error('Provide either --staged or both --base <sha> and --head <sha>.')
    }
    const mbRes = runGit(repoRoot, ['merge-base', baseRef, headRef])
    if (mbRes.status === 0 && mbRes.stdout.trim()) {
      baseRef = mbRes.stdout.trim()
    }
    diffArgs = ['diff', '--no-color', '--no-ext-diff', '-U0', `${baseRef}..${headRef}`]
    nameStatusArgs = ['diff', '--name-status', '--no-renames', `${baseRef}..${headRef}`]
  }

  const diffRes = runGit(repoRoot, diffArgs)
  if (diffRes.status !== 0) {
    throw new Error(`git diff failed: ${(diffRes.stderr || '').trim()}`)
  }
  const nsRes = runGit(repoRoot, nameStatusArgs)
  if (nsRes.status !== 0) {
    throw new Error(`git diff --name-status failed: ${(nsRes.stderr || '').trim()}`)
  }

  const activeFiles = new Set()
  const deletedFiles = new Set()
  for (const row of nsRes.stdout.split(/\r?\n/)) {
    if (!row.trim()) continue
    const [status = '', file = ''] = row.split('\t')
    if (status.startsWith('D')) deletedFiles.add(file)
    else if (file) activeFiles.add(file)
  }

  const { addedEntries } = parseUnifiedDiffAddedLines(diffRes.stdout)
  const fileContents = new Map()
  for (const file of activeFiles) {
    if (!isTestFile(file) && !isCodeFile(file)) continue
    const spec = staged ? `:${file}` : `${headRef}:${file}`
    const content = readGitBlob(repoRoot, spec)
    if (content != null) fileContents.set(file, content)
  }

  const violations = []
  for (const file of activeFiles) {
    if (!isTestFile(file)) continue
    const content = fileContents.get(file)
    if (content != null) violations.push(...findEmptyTests(file, content))
  }
  violations.push(...findBareSkipsInDiff(addedEntries, fileContents))
  violations.push(...findUnreasonedSuppressionsInDiff(addedEntries, fileContents))

  const touchedRatchet =
    activeFiles.has(SPEC_HYGIENE_PATH) ||
    deletedFiles.has(SPEC_HYGIENE_PATH) ||
    activeFiles.has(GO_LAYER_BASELINE_PATH) ||
    deletedFiles.has(GO_LAYER_BASELINE_PATH)

  if (touchedRatchet) {
    violations.push(
      ...checkRatchetCeilings({
        baseSpecText: readGitBlob(repoRoot, `${baseRef}:${SPEC_HYGIENE_PATH}`),
        targetSpecText: readGitBlob(repoRoot, staged ? `:${SPEC_HYGIENE_PATH}` : `${headRef}:${SPEC_HYGIENE_PATH}`),
        baseGoBaselineText: readGitBlob(repoRoot, `${baseRef}:${GO_LAYER_BASELINE_PATH}`),
        targetGoBaselineText: readGitBlob(
          repoRoot,
          staged ? `:${GO_LAYER_BASELINE_PATH}` : `${headRef}:${GO_LAYER_BASELINE_PATH}`,
        ),
      }),
    )
  }

  return {
    violations,
    scannedFiles: activeFiles.size,
    addedLines: addedEntries.length,
  }
}

function parseArgs(argv) {
  const opts = { staged: false, base: '', head: '' }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--staged') opts.staged = true
    else if (arg === '--base') {
      if (argv[i + 1] === undefined) throw new Error('missing value for --base')
      opts.base = argv[i + 1]
      i += 1
    } else if (arg === '--head') {
      if (argv[i + 1] === undefined) throw new Error('missing value for --head')
      opts.head = argv[i + 1]
      i += 1
    } else {
      throw new Error(`unknown argument: ${arg}`)
    }
  }
  return opts
}

export function main(argv = process.argv.slice(2), { cwd = process.cwd(), stdout = process.stdout, stderr = process.stderr } = {}) {
  let opts
  try {
    opts = parseArgs(argv)
  } catch (err) {
    stderr.write(`[test-hygiene] ${err.message}\n`)
    return 2
  }
  let result
  try {
    result = runHygieneCheck({ cwd, ...opts })
  } catch (err) {
    stderr.write(`[test-hygiene] ${err.message}\n`)
    return 1
  }
  if (result.violations.length > 0) {
    for (const v of result.violations) {
      stderr.write(`[test-hygiene] FAIL ${v.file}:${v.line} [${v.rule}]: ${v.detail}\n  Fix: ${v.fix}\n`)
    }
    return 1
  }
  stdout.write(`[test-hygiene] PASS (${result.scannedFiles} file(s), ${result.addedLines} added line(s))\n`)
  return 0
}

if (
  process.argv[1] &&
  existsSync(process.argv[1]) &&
  realpathSync(process.argv[1]) === realpathSync(fileURLToPath(import.meta.url))
) {
  process.exitCode = main()
}
