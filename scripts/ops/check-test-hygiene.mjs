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

function looksLikeRegexStart(prevSignificant) {
  if (!prevSignificant) return true
  if (prevSignificant.postfixIncDec) return false
  if ('([,{;=!:?&|+-*%^~'.includes(prevSignificant.char)) return true
  return /^(?:return|typeof|case|in|of|throw|yield|await|void|delete|new|else|do)$/.test(
    prevSignificant.word,
  )
}

function updatePrevSignificant(state, codeSoFar, ch) {
  if (/\s/.test(ch)) return
  if (/[A-Za-z0-9_$]/.test(ch)) {
    const tail = codeSoFar.match(/[A-Za-z0-9_$]+$/)
    state.word = tail ? tail[0] : ch
    state.char = ch
    state.postfixIncDec = false
  } else {
    state.postfixIncDec = (ch === '+' || ch === '-') && /(?:\+\+|--)$/.test(codeSoFar)
    state.word = ''
    state.char = ch
  }
}

/**
 * Single-pass file lexer returning per-line `{ code, comments, codeNoStrings }`
 * (1-based indexed at slot `line - 1`). Tracks multi-line block comments,
 * Go raw strings, JS template literals, Python triple-quoted strings, and
 * common JS regex literals so string fixtures never trigger comment rules
 * and multi-line block comments never evade suppression checks.
 */
export function scanFileLines(filePath, content) {
  const src = String(content || '')
  const isPython = String(filePath || '').endsWith('.py')
  const isGo = String(filePath || '').endsWith('.go')
  const lines = [{ code: '', comments: [], codeNoStrings: '', inMultilineString: false, inBlockComment: false }]

  const pushNewLine = (startsInMultiline = false, startsInBlockComment = false) => {
    lines.push({ code: '', comments: [], codeNoStrings: '', inMultilineString: startsInMultiline, inBlockComment: startsInBlockComment })
  }
  const cur = () => lines[lines.length - 1]
  const appendComment = (ch, sameBlock) => {
    if (ch === '\n') {
      pushNewLine()
      return
    }
    const c = cur()
    if (sameBlock && c.comments.length > 0) {
      c.comments[c.comments.length - 1] += ch
    } else {
      c.comments.push(ch)
    }
  }

  let mode = 'code' // 'code' | 'line-comment' | 'block-comment' | 'str' | 'triple' | 'regex'
  let delim = ''
  let inRegexClass = false
  const prevSig = { char: '', word: '', postfixIncDec: false }

  for (let i = 0; i < src.length; i += 1) {
    const ch = src[i]
    const next = src[i + 1]

    if (mode === 'line-comment') {
      if (ch === '\n') {
        mode = 'code'
        pushNewLine()
      } else {
        appendComment(ch, true)
      }
      continue
    }

    if (mode === 'block-comment') {
      if (ch === '*' && next === '/') {
        appendComment('*/', true)
        i += 1
        mode = 'code'
        continue
      }
      if (ch === '\n') {
        pushNewLine(false, true)
        cur().comments.push('')
      } else {
        appendComment(ch, true)
      }
      continue
    }

    if (mode === 'triple') {
      if (ch === '\\' && next !== undefined) {
        if (next === '\n') {
          cur().code += '\\'
          pushNewLine()
        } else {
          cur().code += ch + next
        }
        i += 1
        continue
      }
      if (src.startsWith(delim, i)) {
        cur().code += delim
        i += 2
        mode = 'code'
        prevSig.char = '"'
        prevSig.word = ''
        continue
      }
      if (ch === '\n') {
        pushNewLine(true)
      } else {
        cur().code += ch
      }
      continue
    }

    if (mode === 'str') {
      const allowBackslash = !(isGo && delim === '`')
      if (allowBackslash && ch === '\\' && next !== undefined) {
        if (next === '\n') {
          cur().code += '\\'
          pushNewLine(delim === '`')
        } else {
          cur().code += ch + next
        }
        i += 1
        continue
      }
      if (ch === delim) {
        cur().code += ch
        mode = 'code'
        prevSig.char = delim
        prevSig.word = ''
        continue
      }
      if (ch === '\n') {
        if (delim === '`') {
          pushNewLine(true)
        } else {
          // Single-line string terminated defensively on raw newline.
          mode = 'code'
          pushNewLine(false)
        }
      } else {
        cur().code += ch
      }
      continue
    }

    if (mode === 'regex') {
      cur().code += ch
      if (ch === '\\' && next !== undefined && next !== '\n') {
        cur().code += next
        i += 1
        continue
      }
      if (ch === '[') inRegexClass = true
      else if (ch === ']') inRegexClass = false
      else if (ch === '/' && !inRegexClass) {
        mode = 'code'
        prevSig.char = '/'
        prevSig.word = ''
        continue
      } else if (ch === '\n') {
        mode = 'code'
        pushNewLine()
      }
      continue
    }

    // mode === 'code'
    if (ch === '\n') {
      pushNewLine()
      continue
    }
    if (isPython) {
      if (ch === '#') {
        mode = 'line-comment'
        cur().comments.push('#')
        continue
      }
      if (src.startsWith('"""', i) || src.startsWith("'''", i)) {
        delim = src.slice(i, i + 3)
        cur().code += delim
        cur().codeNoStrings += '""'
        i += 2
        mode = 'triple'
        continue
      }
      if (ch === '"' || ch === "'") {
        delim = ch
        cur().code += ch
        cur().codeNoStrings += '""'
        mode = 'str'
        continue
      }
      cur().code += ch
      cur().codeNoStrings += ch
      updatePrevSignificant(prevSig, cur().codeNoStrings, ch)
      continue
    }

    if (ch === '/' && next === '/') {
      mode = 'line-comment'
      cur().comments.push('//')
      i += 1
      continue
    }
    if (ch === '/' && next === '*') {
      mode = 'block-comment'
      cur().comments.push('/*')
      cur().inBlockComment = true
      i += 1
      continue
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      delim = ch
      cur().code += ch
      cur().codeNoStrings += '""'
      mode = 'str'
      continue
    }
    if (!isGo && ch === '/' && looksLikeRegexStart(prevSig)) {
      cur().code += ch
      cur().codeNoStrings += '/re/'
      mode = 'regex'
      inRegexClass = false
      continue
    }
    cur().code += ch
    cur().codeNoStrings += ch
    updatePrevSignificant(prevSig, cur().codeNoStrings, ch)
  }

  return lines.map((entry) => ({
    code: entry.code,
    codeNoStrings: entry.codeNoStrings,
    comments: entry.comments.filter((c) => c.length > 0),
    commentText: entry.comments.filter((c) => c.length > 0).join(' '),
    inMultilineString: entry.inMultilineString,
    inBlockComment: entry.inBlockComment,
  }))
}

/** Build a comment/string-masked version of a file preserving exact line count and length offsets. */
function buildMaskedCodeForTests(filePath, content) {
  return scanFileLines(filePath, content)
    .map((entry) => entry.codeNoStrings)
    .join('\n')
}

function findBalancedBraceBody(text, openBraceIdx) {
  let depth = 0
  for (let i = openBraceIdx; i < text.length; i += 1) {
    if (text[i] === '{') depth += 1
    else if (text[i] === '}') {
      depth -= 1
      if (depth === 0) return text.slice(openBraceIdx + 1, i)
    }
  }
  return null
}

function isMaskedBodyEmpty(body) {
  return body.replace(/\s+/g, '') === ''
}

function findGoEmptyTests(filePath, content) {
  const violations = []
  const masked = buildMaskedCodeForTests(filePath, content)
  const patterns = [
    /func\s+(Test[A-Za-z0-9_]*)\s*\([^)]*\*testing\.T[^)]*\)\s*\{/g,
    /\.Run\s*\(\s*""\s*,\s*func\s*\([^)]*\*testing\.T[^)]*\)\s*\{/g,
    /\.Run\s*\(\s*[A-Za-z_][A-Za-z0-9_.]*\s*,\s*func\s*\([^)]*\*testing\.T[^)]*\)\s*\{/g,
  ]
  for (const re of patterns) {
    for (const match of masked.matchAll(re)) {
      const openIdx = match.index + match[0].length - 1
      const body = findBalancedBraceBody(masked, openIdx)
      if (body !== null && isMaskedBodyEmpty(body)) {
        const name = match[1] || 't.Run subtest'
        violations.push({
          file: filePath,
          line: lineNumberAt(masked, match.index),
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
  const masked = buildMaskedCodeForTests(filePath, content)
  const re =
    /(?:^|[\s;(])(test|it)(?:\.each\s*\([\s\S]*?\))?\s*\(\s*(?:""|[A-Za-z_$][A-Za-z0-9_$.]*)\s*,\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][A-Za-z0-9_$]*)\s*=>\s*\{|(?:^|[\s;(])(test|it)(?:\.each\s*\([\s\S]*?\))?\s*\(\s*(?:""|[A-Za-z_$][A-Za-z0-9_$.]*)\s*,\s*(?:async\s*)?function(?:\s+\w+)?\s*\([^)]*\)\s*\{/g
  for (const match of masked.matchAll(re)) {
    const fnName = match[1] || match[2]
    const openIdx = match.index + match[0].length - 1
    const body = findBalancedBraceBody(masked, openIdx)
    if (body !== null && isMaskedBodyEmpty(body)) {
      violations.push({
        file: filePath,
        line: lineNumberAt(masked, match.index + match[0].indexOf(fnName)),
        rule: 'empty_test_body',
        detail: `Empty JS/TS test body (${fnName})`,
        fix: 'Add meaningful assertions verifying observable behavior, or delete the empty test case.',
      })
    }
  }
  return violations
}

function isPythonBodyEmpty(rawBodyLines) {
  let inDocstring = ''
  let sawDocstring = false
  for (const raw of rawBodyLines) {
    const stripped = stripPythonTrailingComment(raw).trim()
    if (!stripped) continue
    if (inDocstring) {
      if (stripped.includes(inDocstring)) inDocstring = ''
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

function findPythonEmptyTests(filePath, content) {
  const violations = []
  const lines = String(content || '').split(/\r?\n/)
  const headerStartRe = /^([ \t]*)(?:async\s+)?def\s+(test_[A-Za-z0-9_]*)\s*\(/
  for (let i = 0; i < lines.length; i += 1) {
    const match = headerStartRe.exec(lines[i])
    if (!match) continue
    const indent = match[1].length
    const name = match[2]
    // Track parentheses across multi-line Python signatures until the closing `:` header terminator.
    let parenDepth = 0
    let headerEnd = -1
    let inlineBody = ''
    for (let k = i; k < lines.length; k += 1) {
      const codePart = stripPythonTrailingComment(lines[k])
      for (let c = 0; c < codePart.length; c += 1) {
        const ch = codePart[c]
        if (ch === '(') parenDepth += 1
        else if (ch === ')') parenDepth = Math.max(0, parenDepth - 1)
        else if (ch === ':' && parenDepth === 0) {
          headerEnd = k
          inlineBody = codePart.slice(c + 1)
          break
        }
      }
      if (headerEnd !== -1) break
    }
    if (headerEnd === -1) continue
    if (inlineBody.trim() !== '') {
      if (isPythonBodyEmpty([inlineBody])) {
        violations.push({
          file: filePath,
          line: i + 1,
          rule: 'empty_test_body',
          detail: `Empty Python test body (${name})`,
          fix: 'Add assertions covering the expected behavior, or delete the empty test function.',
        })
      }
      i = headerEnd
      continue
    }
    const bodyLines = []
    for (let j = headerEnd + 1; j < lines.length; j += 1) {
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
    i = headerEnd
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

function stripCommentDelimiters(commentText) {
  return String(commentText || '')
    .replace(/\/\*|\*\/|\/\//g, ' ')
    .replace(/\*/g, ' ')
    .replace(/\s+/g, '')
}

function lineInfoFor(file, line, text, lineCtxCache, fileContents) {
  if (fileContents.has(file)) {
    if (!lineCtxCache.has(file)) {
      lineCtxCache.set(file, scanFileLines(file, fileContents.get(file)))
    }
    const arr = lineCtxCache.get(file)
    if (line >= 1 && line <= arr.length) return arr[line - 1]
  }
  return scanFileLines(file, text)[0]
}

function hasReasonComment(info, file, line, lineCtxCache, fileContents) {
  if (stripCommentDelimiters(info.commentText).length >= 4) return true
  if (fileContents.has(file) && line >= 2) {
    if (!lineCtxCache.has(file)) {
      lineCtxCache.set(file, scanFileLines(file, fileContents.get(file)))
    }
    const prev = lineCtxCache.get(file)[line - 2]
    if (prev && prev.code.trim() === '' && stripCommentDelimiters(prev.commentText).length >= 4) {
      return true
    }
  }
  return false
}

function hasBareSkipOutsideStrings(code, lang) {
  let quote = ''
  for (let i = 0; i < code.length; i += 1) {
    const ch = code[i]
    if (quote) {
      if (ch === '\\' && !(lang === 'go' && quote === '`')) {
        i += 1
        continue
      }
      if (ch === quote) quote = ''
      continue
    }
    if (ch === '"' || ch === "'" || (lang === 'go' && ch === '`')) {
      quote = ch
      continue
    }
    if (lang === 'go') {
      const rest = code.slice(i)
      const match = rest.match(/^[A-Za-z_]\w*\.(SkipNow|Skipf?)\s*\(\s*(?:"\s*"|`\s*`)?\s*\)/)
      if (match && (i === 0 || !/[A-Za-z0-9_]/.test(code[i - 1]))) {
        return true
      }
    } else if (lang === 'py') {
      const rest = code.slice(i)
      if (i === 0 && /^@(?:unittest|pytest\.mark)\.skip\s*(?:\(\s*(?:reason\s*=\s*)?(?:"\s*"|'\s*')?\s*\))?$/.test(rest.trim())) {
        return true
      }
      const match = rest.match(/^pytest\.skip\s*\(\s*(?:reason\s*=\s*)?(?:"\s*"|'\s*')?\s*\)/)
      if (match && (i === 0 || !/[A-Za-z0-9_]/.test(code[i - 1]))) {
        return true
      }
    }
  }
  return false
}

export function findBareSkipsInDiff(addedEntries, fileContents = new Map()) {
  const violations = []
  const lineCtxCache = new Map()
  for (const { file, line, text } of addedEntries) {
    if (!isTestFile(file)) continue
    const info = lineInfoFor(file, line, text, lineCtxCache, fileContents)
    if (info.inMultilineString) continue
    if (file.endsWith('_test.go')) {
      if (hasBareSkipOutsideStrings(info.code, 'go')) {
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
      if (hasBareSkipOutsideStrings(info.code.trim(), 'py')) {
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
    if (/\b(?:it|test|describe)\.(?:skip|todo)\s*\(|\b(?:xit|xtest|xdescribe)\s*\(/.test(info.codeNoStrings)) {
      if (!hasReasonComment(info, file, line, lineCtxCache, fileContents)) {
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
  const nolintMatch = commentText.match(/(?:\/\/|\/\*|\*|^)\s*nolint\b([^\n*]*)/)
  if (nolintMatch && /nolint/.test(commentText)) {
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

  const disableMatch = commentText.match(/(?:^|\/\/|\/\*|\*)\s*(?:eslint|oxlint)-disable(?:-next-line|-line)?\b([\s\S]*?)(?:\*\/|$)/)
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
    const reasonPart = rest.slice(sepIdx + 2).replace(/\*/g, '').replace(/\s+/g, '')
    if (!rulesPart || reasonPart.length < 4) {
      return {
        detail: `Incomplete lint disable comment: ${commentText.trim().slice(0, 100)}`,
        fix: 'List the specific rule and append "-- <reason>" (>= 4 non-space chars), or fix the lint finding.',
      }
    }
  }

  if (/(?:^|\/\/|\/\*|\*)\s*@ts-nocheck\b/.test(commentText)) {
    return {
      detail: 'Disallowed @ts-nocheck comment in non-generated file',
      fix: 'Remove @ts-nocheck and resolve the underlying TypeScript errors.',
    }
  }

  const tsDirMatch = commentText.match(/(?:^|\/\/|\/\*|\*)\s*(@ts-(?:ignore|expect-error))\b([\s\S]*?)(?:\*\/|$)/)
  if (tsDirMatch) {
    const reason = tsDirMatch[2].replace(/^\s*(?:--|:|-)?\s*/, '').replace(/\*/g, '').replace(/\s+/g, '')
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
    const hasBracketCode = /^\[\s*(?=[A-Za-z0-9_])[A-Za-z0-9_.,\s-]*\]/.test(rest)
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

function fullBlockCommentAt(file, line, fallbackText, lineCtxCache, fileContents) {
  const info = lineInfoFor(file, line, fallbackText, lineCtxCache, fileContents)
  if (!info.commentText) return ''
  const needsMerge =
    fileContents.has(file) &&
    (info.inBlockComment || info.commentText.includes('/*')) &&
    !info.commentText.includes('*/')
  if (!needsMerge) {
    return info.commentText
  }
  const arr = lineCtxCache.get(file)
  if (!arr) return info.commentText
  const parts = [info.commentText]
  for (let idx = line; idx < arr.length; idx += 1) {
    const nextEntry = arr[idx]
    if (!nextEntry || !nextEntry.inBlockComment || !nextEntry.commentText) break
    parts.push(nextEntry.commentText)
    if (nextEntry.commentText.includes('*/')) break
  }
  return parts.join(' ')
}

export function findUnreasonedSuppressionsInDiff(addedEntries, fileContents = new Map()) {
  const violations = []
  const lineCtxCache = new Map()
  for (const { file, line, text } of addedEntries) {
    if (!isCodeFile(file)) continue
    if (isGeneratedFile(file, fileContents.get(file) || '')) continue
    const isPython = file.endsWith('.py')
    const commentText = isPython
      ? lineInfoFor(file, line, text, lineCtxCache, fileContents).commentText
      : fullBlockCommentAt(file, line, text, lineCtxCache, fileContents)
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

/**
 * Strictly parse `BASELINE_CEILINGS = Object.freeze({ ... })`.
 * Every entry must be a plain base-10 non-negative integer literal; expressions,
 * hex numbers, or identifiers return `null` so checkRatchetCeilings fails closed.
 */
export function parseSpecHygieneCeilings(sourceText) {
  // Strip comments and string literals BEFORE locating the object body so `/* }) */` or `// })` cannot truncate capture.
  const stripped = scanFileLines('check-spec-hygiene.mjs', String(sourceText || ''))
    .map((entry) => entry.codeNoStrings)
    .join('\n')
  const match = stripped.match(
    /export\s+const\s+BASELINE_CEILINGS\s*=\s*Object\.freeze\(\s*\{([\s\S]*?)\}\s*\)/,
  )
  if (!match) return null
  const trimmed = match[1].trim()
  if (!trimmed) return {}
  const out = {}
  const parts = trimmed.split(',')
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i].trim()
    if (!part) {
      if (i === parts.length - 1) continue
      return null
    }
    const kv = part.match(/^([A-Za-z_][A-Za-z0-9_]*)\s*:\s*(0|[1-9]\d*)$/)
    if (!kv) return null
    out[kv[1]] = Number(kv[2])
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
            detail: 'Could not strictly parse BASELINE_CEILINGS integer literals in scripts/ops/check-spec-hygiene.mjs',
            fix: 'Keep every BASELINE_CEILINGS entry as a plain non-negative base-10 integer literal and only lower values.',
          })
        } else {
          for (const [key, baseVal] of Object.entries(baseCeilings)) {
            if (!Object.hasOwn(targetCeilings, key)) {
              violations.push({
                file: SPEC_HYGIENE_PATH,
                line: 1,
                rule: 'ratchet_loosened',
                detail: `BASELINE_CEILINGS.${key} (was ${baseVal}) was removed`,
                fix: `Restore ${key}: ${baseVal} (or lower). Removing keys bypasses effectiveCeilings enforcement.`,
              })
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
      if (!Array.isArray(targetJson?.entries)) {
        violations.push({
          file: GO_LAYER_BASELINE_PATH,
          line: 1,
          rule: 'ratchet_loosened',
          detail: `${GO_LAYER_BASELINE_PATH} field "entries" must be an array`,
          fix: 'Keep "entries" as a JSON array of { source, target, origin } objects.',
        })
        return violations
      }
      const baseKeys = new Set(
        (Array.isArray(baseJson?.entries) ? baseJson.entries : [])
          .filter((e) => e && typeof e === 'object' && typeof e.source === 'string' && typeof e.target === 'string')
          .map((e) => `${e.source} -> ${e.target}`),
      )
      for (const entry of targetJson.entries) {
        if (!entry || typeof entry !== 'object' || typeof entry.source !== 'string' || !entry.source.trim() || typeof entry.target !== 'string' || !entry.target.trim()) {
          violations.push({
            file: GO_LAYER_BASELINE_PATH,
            line: 1,
            rule: 'ratchet_loosened',
            detail: `Malformed entry in ${GO_LAYER_BASELINE_PATH}: each entry must be an object with non-empty string source and target`,
            fix: 'Repair the entry object with { source, target, origin } fields.',
          })
          continue
        }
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
  let remainingOld = 0
  let remainingNew = 0
  let inHunk = false

  for (const rawLine of String(diffText || '').split('\n')) {
    if (!inHunk && rawLine.startsWith('diff --git ')) {
      const match = rawLine.match(/^diff --git a\/(.+?) b\/(.+)$/)
      currentFile = match ? match[2].replace(/^"|"$/g, '') : ''
      newLineNo = 0
      continue
    }
    if (!inHunk && rawLine.startsWith('@@ ')) {
      const match = rawLine.match(/^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/)
      if (match) {
        remainingOld = match[2] === undefined ? 1 : Number(match[2])
        newLineNo = Number(match[3])
        remainingNew = match[4] === undefined ? 1 : Number(match[4])
        inHunk = remainingOld > 0 || remainingNew > 0
      }
      continue
    }
    if (!currentFile || !inHunk) continue
    if (rawLine.startsWith('+')) {
      touchedFiles.add(currentFile)
      addedEntries.push({ file: currentFile, line: newLineNo, text: rawLine.slice(1) })
      newLineNo += 1
      remainingNew = Math.max(0, remainingNew - 1)
    } else if (rawLine.startsWith('-')) {
      remainingOld = Math.max(0, remainingOld - 1)
    } else if (rawLine.startsWith(' ')) {
      newLineNo += 1
      remainingOld = Math.max(0, remainingOld - 1)
      remainingNew = Math.max(0, remainingNew - 1)
    } else if (rawLine.startsWith('\\')) {
      continue
    }
    if (remainingOld === 0 && remainingNew === 0) {
      inHunk = false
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
    diffArgs = ['diff', '--cached', '--no-color', '--no-ext-diff', '--no-renames', '-U0', baseRef]
    nameStatusArgs = ['diff', '--cached', '--name-status', '--no-renames', baseRef]
  } else {
    if (!baseRef || !headRef) {
      throw new Error('Provide either --staged or both --base <sha> and --head <sha>.')
    }
    const mbRes = runGit(repoRoot, ['merge-base', baseRef, headRef])
    if (mbRes.status !== 0 || !mbRes.stdout.trim()) {
      throw new Error(`git merge-base failed for ${baseRef} and ${headRef}: ${(mbRes.stderr || 'no common ancestor').trim()}`)
    }
    baseRef = mbRes.stdout.trim()
    diffArgs = ['diff', '--no-color', '--no-ext-diff', '--no-renames', '-U0', `${baseRef}..${headRef}`]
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
