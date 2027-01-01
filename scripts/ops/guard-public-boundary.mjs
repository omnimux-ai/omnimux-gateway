#!/usr/bin/env node
/**
 * PreToolUse public-repository boundary guard for omnimux-gateway.
 *
 * Enforces repository public boundaries at file-write and shell-write time
 * before unstageable drafts, secrets, local host configs, or private ops
 * details are written inside the public checkout or its linked worktrees.
 *
 * Supports both Antigravity (`toolCall`) and DSH / Claude Code (`tool_input`)
 * PreToolUse protojson / JSON contracts, and fails safe (exit 0) for targets
 * outside this repository (including separate private operations checkouts).
 */

import { spawnSync } from 'node:child_process'
import { lstatSync, realpathSync } from 'node:fs'
import { dirname, isAbsolute, relative, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { inspectPublicBoundaryPath, inspectPublicBoundaryText } from './check-public-boundary.mjs'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'

const scriptRepo = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..')

const WRITE_TOOL_NAMES = new Set([
  'edit',
  'write',
  'edit_file',
  'write_file',
  'multiedit',
  'write_to_file',
  'replace_file_content',
  'multi_replace_file_content',
])

const SHELL_TOOL_NAMES = new Set(['bash', 'run_command', 'pwsh'])

const SELF_EXEMPT_FILES = new Set([
  'scripts/ops/check-public-boundary.mjs',
  'scripts/ops/check-public-boundary.test.mjs',
  'scripts/ops/check-pr-body.mjs',
  'scripts/ops/check-pr-body.test.mjs',
  'scripts/ops/guard-public-boundary.mjs',
  'scripts/ops/guard-public-boundary.test.mjs',
])

const EXTRA_SUPPLIER_TERMS = ['tikhub', 'geelark', 'zernio', 'tokens-flow', 'muse2api', 'social-data-tikhub']
const ALL_SUPPLIER_TERMS = [...new Set([...SUPPLIER_TERMS, ...EXTRA_SUPPLIER_TERMS])]

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

const CUSTOMER_SUPPLIER_RE = new RegExp(`\\b(?:${SUPPLIER_TERMS.map(escapeRegExp).join('|')})\\b`, 'i')
const ALL_SUPPLIER_RE = new RegExp(`\\b(?:${ALL_SUPPLIER_TERMS.map(escapeRegExp).join('|')})\\b`, 'i')

const CUSTOMER_SUPPLIER_SURFACE_RE =
  /^(?:cli\/(?:skill|plugin)\/|web\/src\/features\/(?:pricing|omnimux-landing)\/|docs\/(?:openapi|plugin-api)\/|modelcontracts\/contracts\.json$)/i
const AGENT_SCRATCH_SUPPLIER_SURFACE_RE =
  /^(?:\.agents\/|\.agent-reports\/|\.scratch\/|README(?:\.[^/]+)?$|AGENTS\.md$)/i

const AD_HOC_DB_DUMP_RE = /(?:^|\/)[^/]+\.(?:sql|sql\.gz|dump)$/i
const ALLOWED_SQL_PREFIX_RE = /^(?:bin|supabase|services)\//i
const ALLOWED_MODEL_SQL_RE = /^model\/.*(?:migration|testdata)/i
const BACKUP_DIR_RE = /(?:^|\/)backups-[^/]+\//i
const BLACK_CARDS_SQL_RE = /black-cards[^/]*\.sql$/i

const PEM_PRIVATE_KEY_RE = /-----BEGIN (?:RSA |EC |DSA |OPENSSH |ENCRYPTED )?PRIVATE KEY-----/
const API_KEY_TOKEN_RE = /\bsk-(?:proj-|ant-api\d+-)?[A-Za-z0-9_-]{24,}\b/g
const CLOUD_TOKEN_RE = /\b(?:ghp_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{22,}|AKIA[0-9A-Z]{16})\b/
const PLACEHOLDER_TOKEN_RE = /(?:your[-_]|test[-_]|fake|example|dummy|placeholder|abcd1234)/i

const WRITE_ALL_ARGS = new Set(['mkdir', 'touch', 'tee', 'truncate'])
const WRITE_LAST_ARG = new Set(['cp', 'mv', 'install', 'ln', 'link', 'rsync'])
const GIT_GLOBAL_VALUE_FLAGS = new Set([
  '-C',
  '-c',
  '--git-dir',
  '--work-tree',
  '--namespace',
  '--super-prefix',
  '--config-env',
])
const GIT_ADD_VALUE_FLAGS = new Set(['--chmod', '--pathspec-from-file'])

function canonicalTarget(fullPath) {
  let ancestor = resolve(fullPath)
  const missing = []
  for (;;) {
    try {
      lstatSync(ancestor)
      return resolve(realpathSync(ancestor), ...missing)
    } catch (error) {
      if (error.code !== 'ENOENT') throw error
      const parent = dirname(ancestor)
      if (parent === ancestor) throw error
      missing.unshift(relative(parent, ancestor))
      ancestor = parent
    }
  }
}

function existingDirectory(fullPath) {
  let current = fullPath
  for (;;) {
    try {
      return lstatSync(current).isDirectory() ? current : dirname(current)
    } catch (error) {
      if (error.code !== 'ENOENT' || dirname(current) === current) throw error
      current = dirname(current)
    }
  }
}

function git(args, cwd) {
  const env = { ...process.env }
  for (const key of Object.keys(env)) {
    if (key.startsWith('GIT_')) delete env[key]
  }
  env.LC_ALL = 'C'
  env.LANGUAGE = 'C'
  env.GIT_OPTIONAL_LOCKS = '0'
  return spawnSync('git', ['--no-optional-locks', ...args], {
    cwd,
    env,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  })
}

function normalizeCommonDir(raw) {
  const trimmed = String(raw || '').trim()
  if (!trimmed) return ''
  try {
    return canonicalTarget(trimmed).replace(/\\/g, '/').replace(/\/+$/, '')
  } catch {
    return trimmed.replace(/\\/g, '/').replace(/\/+$/, '')
  }
}

function gitCommonDir(cwd) {
  const res = git(['rev-parse', '--path-format=absolute', '--git-common-dir'], cwd)
  if (res.error || res.status !== 0) return ''
  return normalizeCommonDir(res.stdout)
}

function gitTopLevel(cwd) {
  const res = git(['rev-parse', '--show-toplevel'], cwd)
  if (res.error || res.status !== 0) return ''
  return normalizeCommonDir(res.stdout)
}

const GUARDED_COMMON_DIR = gitCommonDir(scriptRepo)

function resolveRepoRelativeTarget(filePath, cwd) {
  if (!filePath) return null
  const raw = isAbsolute(filePath) ? filePath : resolve(cwd, filePath)
  let fullPath
  let dir
  try {
    fullPath = canonicalTarget(raw)
    dir = existingDirectory(fullPath)
  } catch {
    return null
  }

  const targetCommon = gitCommonDir(dir)
  if (!targetCommon || (GUARDED_COMMON_DIR && targetCommon !== GUARDED_COMMON_DIR)) {
    return null
  }
  const top = gitTopLevel(dir)
  if (!top) return null
  const relPath = relative(top, fullPath).replace(/\\/g, '/')
  if (!relPath || relPath.startsWith('..') || relPath === '.git' || relPath.startsWith('.git/')) {
    return null
  }
  return { fullPath, relPath }
}

function inspectPathInsideRepo(relPath) {
  const findings = inspectPublicBoundaryPath(relPath)
  if (BACKUP_DIR_RE.test(relPath) || BLACK_CARDS_SQL_RE.test(relPath)) {
    findings.push(`${relPath}: forbidden ad-hoc database backup/dump path`)
  } else if (
    AD_HOC_DB_DUMP_RE.test(relPath) &&
    !ALLOWED_SQL_PREFIX_RE.test(relPath) &&
    !ALLOWED_MODEL_SQL_RE.test(relPath)
  ) {
    findings.push(`${relPath}: forbidden ad-hoc SQL/dump file outside migration directories`)
  }
  return findings
}

function inspectContentInsideRepo(relPath, content) {
  if (!content) return []
  const findings = [...inspectPublicBoundaryText(relPath, content)]
  if (SELF_EXEMPT_FILES.has(relPath)) return findings
  const lines = String(content).split('\n')
  const isTestLike = /(?:^|\/)(?:\.gitleaks\.toml|.*(?:_test\.go|\.test\.[jt]sx?|\.test\.mjs))$/i.test(relPath)

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]
    const loc = `${relPath}:${i + 1}`

    if (CUSTOMER_SUPPLIER_SURFACE_RE.test(relPath)) {
      const m = line.match(CUSTOMER_SUPPLIER_RE)
      if (m) findings.push(`${loc}: supplier term on customer-visible surface (${m[0]})`)
    } else if (AGENT_SCRATCH_SUPPLIER_SURFACE_RE.test(relPath)) {
      const m = line.match(ALL_SUPPLIER_RE)
      if (m) findings.push(`${loc}: supplier term on public/agent surface (${m[0]})`)
    }

    if (relPath !== 'relay/channel/vertex/service_account.go' && PEM_PRIVATE_KEY_RE.test(line)) {
      findings.push(`${loc}: plaintext private key PEM block`)
    }

    if (!isTestLike) {
      API_KEY_TOKEN_RE.lastIndex = 0
      for (const m of line.matchAll(API_KEY_TOKEN_RE)) {
        if (!PLACEHOLDER_TOKEN_RE.test(m[0])) {
          findings.push(`${loc}: potential plaintext API key literal`)
        }
      }
      const cloudMatch = line.match(CLOUD_TOKEN_RE)
      if (cloudMatch && !PLACEHOLDER_TOKEN_RE.test(cloudMatch[0])) {
        findings.push(`${loc}: potential plaintext cloud/GitHub token`)
      }
    }
  }
  return findings
}

export function decideBoundaryWrite({ filePath, content, cwd, toolName }) {
  const rawName = String(toolName || '').toLowerCase().replace(/^.*:/, '')
  if (!WRITE_TOOL_NAMES.has(rawName)) return { decision: 'allow' }

  const resolved = resolveRepoRelativeTarget(String(filePath || '').trim(), cwd)
  if (!resolved) return { decision: 'allow', reason: 'outside-repo' }

  const pathFindings = inspectPathInsideRepo(resolved.relPath)
  if (pathFindings.length > 0) {
    return { decision: 'deny', reason: 'forbidden-path', findings: pathFindings, relPath: resolved.relPath }
  }

  const contentFindings = inspectContentInsideRepo(resolved.relPath, content)
  if (contentFindings.length > 0) {
    return { decision: 'deny', reason: 'boundary-content', findings: contentFindings, relPath: resolved.relPath }
  }

  return { decision: 'allow' }
}

const HEREDOC_MARKER_PREFIX = '__OMNIMUX_HEREDOC_'

function extractCommandAndHeredocs(command) {
  const lines = String(command || '').split('\n')
  const kept = []
  const heredocs = []
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]
    const marker = line.match(/<<-?\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)\1/)
    if (!marker) {
      kept.push(line)
      continue
    }
    const idx = heredocs.length
    const placeholder = `${HEREDOC_MARKER_PREFIX}${idx}__`
    kept.push(line.replace(marker[0], ` ${placeholder} `))
    const delimiter = marker[2]
    const stripTabs = line.includes('<<-')
    const chunk = []
    for (i += 1; i < lines.length; i += 1) {
      const body = stripTabs ? lines[i].replace(/^\t+/, '') : lines[i]
      if (body.trim() === delimiter) break
      chunk.push(lines[i])
    }
    heredocs.push(chunk.join('\n'))
  }
  return { strippedCommand: kept.join('\n'), heredocs }
}

function shellTokens(command) {
  const tokens = []
  let word = ''
  let quote = ''
  const flush = () => {
    if (word) {
      tokens.push(word)
      word = ''
    }
  }
  for (let i = 0; i < command.length; i += 1) {
    const ch = command[i]
    if (quote) {
      if (ch === quote) quote = ''
      else if (ch === '\\' && quote === '"' && i + 1 < command.length) {
        word += command[i + 1]
        i += 1
      } else word += ch
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      continue
    }
    if (ch === '\\' && i + 1 < command.length) {
      word += command[i + 1]
      i += 1
      continue
    }
    if (ch === '\n') {
      flush()
      tokens.push(';')
      continue
    }
    if (/\s/.test(ch)) {
      flush()
      continue
    }
    if (ch === '&' && command[i + 1] === '>') {
      flush()
      tokens.push('>')
      i += 1
      continue
    }
    if (ch === '>' && command[i + 1] === '>') {
      flush()
      tokens.push('>>')
      i += 1
      continue
    }
    if (ch === '>') {
      if (/^\d+$/.test(word)) word = ''
      flush()
      tokens.push('>')
      continue
    }
    if (';&|'.includes(ch)) {
      flush()
      tokens.push(ch)
      continue
    }
    word += ch
  }
  flush()
  return tokens
}

function skipEnvPrefixIndex(tokens) {
  let idx = 0
  while (idx < tokens.length && (/^[A-Za-z_][A-Za-z0-9_]*=/.test(tokens[idx]) || tokens[idx] === 'env')) {
    idx += 1
  }
  return idx
}

function resolveDir(baseCwd, dir) {
  const candidate = isAbsolute(dir) ? dir : resolve(baseCwd, dir)
  try {
    return canonicalTarget(candidate)
  } catch {
    return candidate
  }
}

function resolveCdTarget(tokens, currentCwd) {
  let idx = skipEnvPrefixIndex(tokens)
  const cmdName = tokens[idx] ? tokens[idx].split('/').pop() : ''
  if (cmdName !== 'cd') return null
  idx += 1
  while (idx < tokens.length && tokens[idx].startsWith('-')) {
    if (tokens[idx] === '--') {
      idx += 1
      break
    }
    if (tokens[idx] === '-') return null
    idx += 1
  }
  const dir = tokens[idx]
  if (!dir || dir.includes('$')) return null
  return resolveDir(currentCwd, dir)
}

function commandTokenSegments(command, cwd, inheritedHeredocs = null) {
  const results = []
  let segment = []
  let runningCwd = cwd
  let prevJoinOp = ''
  const parsed = inheritedHeredocs ? { strippedCommand: command, heredocs: inheritedHeredocs } : extractCommandAndHeredocs(command)

  const flush = (nextJoinOp) => {
    const segCwd = runningCwd
    if (segment.length) {
      const cmdIdx = skipEnvPrefixIndex(segment)
      const cmdName = segment[cmdIdx] ? segment[cmdIdx].split('/').pop() : ''
      if (['bash', 'sh', 'zsh', 'dash', 'ksh'].includes(cmdName)) {
        const scriptIdx = segment.findIndex((token, i) => i > cmdIdx && /^-[a-zA-Z]*c[a-zA-Z]*$/.test(token))
        if (scriptIdx !== -1 && segment[scriptIdx + 1]) {
          results.push(...commandTokenSegments(segment[scriptIdx + 1], segCwd))
        }
      }
      results.push({ tokens: segment, cwd: segCwd, prevJoinOp, nextJoinOp, heredocs: parsed.heredocs })
      if (prevJoinOp !== '|' && nextJoinOp !== '|') {
        const cdTarget = resolveCdTarget(segment, segCwd)
        if (cdTarget) runningCwd = cdTarget
      }
    }
    segment = []
    prevJoinOp = nextJoinOp
  }

  for (const token of shellTokens(parsed.strippedCommand)) {
    if (token === '&&' || token === '||' || token === ';' || token === '|' || token === '&') {
      flush(token)
      continue
    }
    segment.push(token)
  }
  flush('')
  return results
}

function stripSegmentRedirects(tokens) {
  const clean = []
  for (let i = 0; i < tokens.length; i += 1) {
    const tok = tokens[i]
    if (tok === '>' || tok === '>>') {
      if (tokens[i + 1] === '&') {
        i += /^\d+$/.test(tokens[i + 2] || '') ? 2 : 1
      } else if (i + 1 < tokens.length) {
        i += 1
      }
      continue
    }
    clean.push(tok)
  }
  return clean
}

function parseGitSegment(tokens, cwd) {
  const cleanTokens = stripSegmentRedirects(tokens)
  let idx = skipEnvPrefixIndex(cleanTokens)
  const cmdName = cleanTokens[idx] ? cleanTokens[idx].split('/').pop() : ''
  if (cmdName.toLowerCase() !== 'git') return null
  idx += 1
  let effectiveCwd = cwd
  while (idx < cleanTokens.length && cleanTokens[idx].startsWith('-')) {
    const flag = cleanTokens[idx]
    if (flag === '--') {
      idx += 1
      break
    }
    if (flag === '-C' && cleanTokens[idx + 1]) {
      effectiveCwd = resolveDir(effectiveCwd, cleanTokens[idx + 1])
      idx += 2
      continue
    }
    if (flag.startsWith('-C') && flag.length > 2) {
      effectiveCwd = resolveDir(effectiveCwd, flag.slice(2))
      idx += 1
      continue
    }
    if (flag.includes('=') || (flag.startsWith('-c') && flag.length > 2)) {
      idx += 1
      continue
    }
    if (GIT_GLOBAL_VALUE_FLAGS.has(flag)) {
      idx += 2
      continue
    }
    idx += 1
  }
  const sub = String(cleanTokens[idx] || '').toLowerCase()
  return { sub, args: cleanTokens.slice(idx + 1), cwd: effectiveCwd }
}

function collectSegmentWriteInfo(tokens, heredocs) {
  const targets = []
  const redirectTargets = []
  const segmentHeredocs = []
  for (let i = 0; i < tokens.length; i += 1) {
    if (tokens[i] !== '>' && tokens[i] !== '>>') continue
    const next = tokens[i + 1]
    if (!next || next === '&' || /^&\d+$/.test(next) || /^\d+$/.test(next)) continue
    targets.push(next)
    redirectTargets.push(next)
    i += 1
  }

  const cmdIdx = skipEnvPrefixIndex(tokens)
  const cmdName = tokens[cmdIdx] ? tokens[cmdIdx].split('/').pop() : ''
  const cleanArgs = []
  for (let i = cmdIdx + 1; i < tokens.length; i += 1) {
    const tok = tokens[i]
    if (tok === '>' || tok === '>>') {
      i += 1
      continue
    }
    if (tok.startsWith(HEREDOC_MARKER_PREFIX)) {
      const match = tok.match(/__OMNIMUX_HEREDOC_(\d+)__/)
      if (match && heredocs[Number(match[1])] !== undefined) {
        segmentHeredocs.push(heredocs[Number(match[1])])
      }
      continue
    }
    if (!tok.startsWith('-')) cleanArgs.push(tok)
  }

  if (cmdName === 'dd') {
    for (const tok of tokens.slice(cmdIdx + 1)) {
      if (tok.startsWith('of=')) targets.push(tok.slice(3))
    }
  } else if (cmdName === 'sed') {
    const inPlace = tokens.slice(cmdIdx + 1).some((t) => t === '-i' || /^-[a-zA-Z]*i/.test(t))
    if (inPlace) {
      targets.push(...cleanArgs.filter((t) => !/^s?[/|#,]/.test(t) && !/^[0-9,$]+[dp]?$/.test(t)))
    }
  } else if (WRITE_ALL_ARGS.has(cmdName)) {
    targets.push(...cleanArgs)
  } else if (WRITE_LAST_ARG.has(cmdName) && cleanArgs.length) {
    targets.push(cleanArgs[cleanArgs.length - 1])
  }

  const heredocText = segmentHeredocs.join('\n')
  const inlineTextParts = []
  if (cmdName === 'echo' || cmdName === 'printf') inlineTextParts.push(cleanArgs.join('\n'))
  if (heredocText) inlineTextParts.push(heredocText)
  return {
    cmdName,
    targets,
    redirectTargets,
    inlineText: inlineTextParts.join('\n'),
    heredocText,
  }
}

export function decideBoundaryBash({ command, cwd }) {
  if (!command || typeof command !== 'string') return { decision: 'allow' }

  const segments = commandTokenSegments(command, cwd)
  let previousInlineText = ''

  for (const seg of segments) {
    const gitCall = parseGitSegment(seg.tokens, seg.cwd)
    if (gitCall && (gitCall.sub === 'add' || gitCall.sub === 'stage')) {
      let stopFlags = false
      for (let i = 0; i < gitCall.args.length; i += 1) {
        const arg = gitCall.args[i]
        if (!stopFlags && arg === '--') {
          stopFlags = true
          continue
        }
        if (!stopFlags && arg.startsWith('-')) {
          if (GIT_ADD_VALUE_FLAGS.has(arg) && !arg.includes('=')) i += 1
          continue
        }
        const resolved = resolveRepoRelativeTarget(arg, gitCall.cwd)
        if (!resolved) continue
        const findings = inspectPathInsideRepo(resolved.relPath)
        if (findings.length > 0) {
          return { decision: 'deny', reason: 'forbidden-git-stage', findings, relPath: resolved.relPath }
        }
      }
    }

    const info = collectSegmentWriteInfo(seg.tokens, seg.heredocs)
    for (const target of info.targets) {
      if (!target || target === '-' || target === '/dev/null' || target === '/dev/stdout') continue
      if (target.startsWith('&') || target.startsWith('$') || target.includes('$(')) continue
      const resolved = resolveRepoRelativeTarget(target, seg.cwd)
      if (!resolved) continue

      const pathFindings = inspectPathInsideRepo(resolved.relPath)
      if (pathFindings.length > 0) {
        return { decision: 'deny', reason: 'forbidden-path', findings: pathFindings, relPath: resolved.relPath }
      }

      const candidateParts = []
      if (info.inlineText && (info.redirectTargets.includes(target) || info.cmdName === 'tee')) {
        candidateParts.push(info.inlineText)
      }
      if (seg.prevJoinOp === '|' && info.cmdName === 'tee' && previousInlineText) {
        candidateParts.push(previousInlineText)
      }

      if (candidateParts.length > 0) {
        const contentFindings = inspectContentInsideRepo(resolved.relPath, candidateParts.join('\n'))
        if (contentFindings.length > 0) {
          return { decision: 'deny', reason: 'boundary-content', findings: contentFindings, relPath: resolved.relPath }
        }
      }
    }

    previousInlineText = seg.nextJoinOp === '|' ? info.inlineText : ''
  }

  return { decision: 'allow' }
}

function extractWriteContent(source) {
  if (!source || typeof source !== 'object') return ''
  const parts = []
  for (const key of [
    'Content',
    'content',
    'CodeContent',
    'code_content',
    'Replacement',
    'replacement',
    'new_string',
    'ReplacementContent',
  ]) {
    if (typeof source[key] === 'string' && source[key]) parts.push(source[key])
  }
  const edits = Array.isArray(source.Edits)
    ? source.Edits
    : Array.isArray(source.edits)
      ? source.edits
      : Array.isArray(source.ReplacementChunks)
        ? source.ReplacementChunks
        : []
  for (const edit of edits) {
    if (!edit || typeof edit !== 'object') continue
    for (const key of ['Replacement', 'replacement', 'new_string', 'ReplacementContent']) {
      if (typeof edit[key] === 'string' && edit[key]) parts.push(edit[key])
    }
  }
  return parts.join('\n')
}

function formatDenyReason(result) {
  const details = (result.findings || []).slice(0, 5).map((f) => `  - ${f}`).join('\n')
  const lines = [
    '🚫【OmniMux 公开仓边界 Hook】拦截写入：本仓库为 AGPL-3.0 公开仓，严禁写入私有运维信息、明文密钥、本机路径或未公开供应商详情。',
    details ? `命中项：\n${details}` : null,
    '👉 请将敏感/内部/运维材料移至独立的私有运维仓库；本公开仓只保留脱敏代码、公开文档与 .env.example。',
  ]
  const localHint = String(process.env.OMNIMUX_PRIVATE_OPS_HINT || '').trim()
  if (localHint) lines.push(localHint)
  return lines.filter(Boolean).join('\n')
}

function resolvePayloadCwd(reportedCwd) {
  if (isAbsolute(String(reportedCwd || ''))) {
    try {
      return canonicalTarget(String(reportedCwd))
    } catch {
      return scriptRepo
    }
  }
  return scriptRepo
}

export function handle(rawInput) {
  const input = JSON.parse(rawInput || '{}')
  const cwd = resolvePayloadCwd(input.cwd)

  if (input && typeof input.toolCall === 'object' && input.toolCall !== null) {
    const rawName = String(input.toolCall.name || '').toLowerCase().replace(/^.*:/, '')
    const args = input.toolCall.args || {}

    let result = { decision: 'allow' }
    if (SHELL_TOOL_NAMES.has(rawName)) {
      const command = String(args.CommandLine || args.command || args.cmd || '').trim()
      result = decideBoundaryBash({ command, cwd })
    } else if (WRITE_TOOL_NAMES.has(rawName)) {
      const filePath = String(args.Path || args.file_path || args.path || args.TargetFile || args.target_file || '').trim()
      result = decideBoundaryWrite({ filePath, content: extractWriteContent(args), cwd, toolName: rawName })
    }

    if (result.decision === 'deny') {
      return { decision: 'deny', reason: formatDenyReason(result) }
    }
    return { decision: 'allow' }
  }

  const hookEventName = input.hook_event_name || 'PreToolUse'
  const rawTool = String(input.tool_name || '').toLowerCase()
  const toolName = rawTool.replace(/^.*:/, '')
  const toolInput = input.tool_input || {}

  const result = SHELL_TOOL_NAMES.has(toolName)
    ? decideBoundaryBash({ command: String(toolInput.command || toolInput.cmd || toolInput.CommandLine || '').trim(), cwd })
    : decideBoundaryWrite({
        filePath: String(toolInput.file_path || toolInput.path || toolInput.Path || toolInput.TargetFile || toolInput.target_file || '').trim(),
        content: extractWriteContent(toolInput),
        cwd,
        toolName,
      })

  const output = { hookEventName, permissionDecision: result.decision }
  if (result.decision === 'deny') {
    output.permissionDecisionReason = formatDenyReason(result)
  }
  return { hookSpecificOutput: output }
}

function main() {
  let rawInput = ''
  process.stdin.setEncoding('utf8')
  process.stdin.on('data', (chunk) => {
    rawInput += chunk
  })
  process.stdin.on('end', () => {
    try {
      process.stdout.write(JSON.stringify(handle(rawInput)) + '\n')
    } catch (err) {
      process.stderr.write(`[guard-public-boundary error] ${err.message}\n`)
      const looksLikeAgy = rawInput.includes('"toolCall"')
      const fallback = looksLikeAgy
        ? { decision: 'allow' }
        : { hookSpecificOutput: { hookEventName: 'PreToolUse', permissionDecision: 'allow' } }
      process.stdout.write(JSON.stringify(fallback) + '\n')
    }
  })
}

const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(resolve(process.argv[1])).href

if (isMain) main()
