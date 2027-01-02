#!/usr/bin/env node
/**
 * scripts/ops/review-packet.mjs
 *
 * 干净上下文评审输入包：将「已提交 diff + 任务需求/PR 正文 + 真实测试证据」
 * 打包为单份 Markdown，交给独立子代理在无作者上下文污染的环境里评审。
 *
 * 用法：
 *   node scripts/ops/review-packet.mjs (--request <file> | --pr-body <file>) \
 *     --evidence <file> [--evidence <file> ...] [--base <ref>] [--out-dir <dir>]
 */

import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { chmodSync, existsSync, mkdirSync, readFileSync, realpathSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { basename, dirname, isAbsolute, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { SUPPLIER_TERMS } from './check-supplier-names.mjs'
import { isGeneratedFile, scanFileLines } from './check-test-hygiene.mjs'

export const DEFAULT_BASE = 'origin/main'
export const DEFAULT_OUT_DIR = join(tmpdir(), 'omnimux-gateway-review')
export const HEAD_BINDING_PREFIX = 7

const NOT_WORD_BEFORE = String.raw`(?<![A-Za-z0-9_-])`
const HOST_USER_PREFIX = ['', 'Users', ''].join('/')
const REPORTS_DIR_PATTERN = /(^|[^A-Za-z0-9_-])\.reports\//
const SUPPLIER_PATTERN = new RegExp(`\\b(?:${SUPPLIER_TERMS.join('|')})\\b`, 'i')

export const SECRET_PATTERNS = [
  { kind: 'OpenAI/Anthropic style API key', pattern: new RegExp(`${NOT_WORD_BEFORE}sk-[A-Za-z0-9_-]{20,}`) },
  { kind: 'GitHub token', pattern: new RegExp(`${NOT_WORD_BEFORE}gh[opsur]_[A-Za-z0-9]{30,}`) },
  { kind: 'GitHub fine-grained token', pattern: new RegExp(`${NOT_WORD_BEFORE}github_pat_[A-Za-z0-9_]{20,}`) },
  { kind: 'Google API key', pattern: new RegExp(`${NOT_WORD_BEFORE}AIza[0-9A-Za-z_-]{35}`) },
  { kind: 'AWS access key id', pattern: new RegExp(`${NOT_WORD_BEFORE}(?:AKIA|ASIA)[0-9A-Z]{16}(?![0-9A-Z])`) },
  { kind: 'Slack token', pattern: new RegExp(`${NOT_WORD_BEFORE}xox[abpr]-[A-Za-z0-9-]{10,}`) },
  { kind: 'Private key', pattern: /-----BEGIN [A-Z ]*PRIVATE KEY-----/ },
]

export class ReviewPacketError extends Error {
  constructor(message) {
    super(message)
    this.name = 'ReviewPacketError'
  }
}

const USAGE =
  '用法：node scripts/ops/review-packet.mjs (--request <file> | --pr-body <file>) --evidence <file> [--evidence <file> ...] [--base <ref>] [--out-dir <dir>]'

export function parseArgs(argv) {
  const options = {
    request: null,
    prBody: null,
    evidence: [],
    base: DEFAULT_BASE,
    outDir: DEFAULT_OUT_DIR,
  }
  for (let i = 0; i < argv.length; i += 1) {
    const raw = argv[i]
    const eq = raw.startsWith('--') ? raw.indexOf('=') : -1
    const flag = eq === -1 ? raw : raw.slice(0, eq)
    const takeValue = () => {
      if (eq !== -1) return raw.slice(eq + 1)
      const value = argv[i + 1]
      if (value === undefined || value.startsWith('--')) {
        throw new ReviewPacketError(`${flag} 缺少参数值。${USAGE}`)
      }
      i += 1
      return value
    }
    if (flag === '--request') options.request = takeValue()
    else if (flag === '--pr-body') options.prBody = takeValue()
    else if (flag === '--evidence') options.evidence.push(takeValue())
    else if (flag === '--base') options.base = takeValue()
    else if (flag === '--out-dir') options.outDir = takeValue()
    else throw new ReviewPacketError(`未知参数：${raw}。${USAGE}`)
  }
  return options
}

function git(cwd, args) {
  const result = spawnSync('git', ['--no-optional-locks', '-c', 'core.quotepath=false', ...args], {
    cwd,
    encoding: 'utf8',
    env: { ...process.env, GIT_OPTIONAL_LOCKS: '0' },
    maxBuffer: 512 * 1024 * 1024,
  })
  if (result.error) throw new ReviewPacketError(`无法执行 git ${args.join(' ')}：${result.error.message}`)
  return { status: result.status, stdout: result.stdout ?? '', stderr: (result.stderr ?? '').trim() }
}

function gitOk(cwd, args, failure) {
  const result = git(cwd, args)
  if (result.status !== 0) {
    throw new ReviewPacketError(`${failure}（git ${args.join(' ')}：${result.stderr || `exit ${result.status}`}）`)
  }
  return result.stdout
}

const strictUtf8 = new TextDecoder('utf-8', { fatal: true })

function readRequiredText(path, label) {
  if (!existsSync(path)) throw new ReviewPacketError(`${label}不存在：${path}`)
  if (!statSync(path).isFile()) throw new ReviewPacketError(`${label}不是文件：${path}`)
  let buffer
  try {
    buffer = readFileSync(path)
  } catch (error) {
    throw new ReviewPacketError(`${label}读取失败：${path}（${error.message}）`)
  }
  const binaryHint = `${label}不是 UTF-8 文本：${path}（截图等二进制材料请直接传递路径）`
  if (buffer.includes(0)) throw new ReviewPacketError(`${binaryHint}（含 NUL 字节）`)
  let text
  try {
    text = strictUtf8.decode(buffer)
  } catch (error) {
    throw new ReviewPacketError(`${binaryHint}（${error.message}）`)
  }
  if (text.trim() === '') throw new ReviewPacketError(`${label}为空：${path}`)
  return text
}

/** 扫描密钥与公开仓边界违禁项；仅返回 `名称:行 种类`，绝不回显匹配值。 */
export function findSecrets(items, { includeBoundary = true } = {}) {
  const findings = []
  for (const { name, text } of items) {
    String(text || '')
      .split('\n')
      .forEach((line, index) => {
        for (const { kind, pattern } of SECRET_PATTERNS) {
          if (pattern.test(line)) findings.push(`${name}:${index + 1} 疑似${kind}`)
        }
        if (!includeBoundary) return
        if (line.includes(HOST_USER_PREFIX)) findings.push(`${name}:${index + 1} 疑似包含本机用户目录路径`)
        if (REPORTS_DIR_PATTERN.test(line)) findings.push(`${name}:${index + 1} 疑似包含内部报告路径`)
        if (SUPPLIER_PATTERN.test(line)) findings.push(`${name}:${index + 1} 疑似包含渠道供应商名称`)
      })
  }
  return findings
}

export function inputHash({ baseSha = '', taskInputs = [], evidence = [] }) {
  const hash = createHash('sha256')
  const field = (value) => {
    const text = String(value)
    hash.update(`${Buffer.byteLength(text)}:`)
    hash.update(text)
  }
  field(baseSha)
  for (const item of taskInputs) {
    field(item.name)
    field(item.text)
  }
  for (const item of evidence) {
    field(item.name)
    field(item.text)
  }
  return hash.digest('hex').slice(0, 8)
}

function realpathLoose(path) {
  let current = resolve(path)
  const rest = []
  while (!existsSync(current)) {
    const parent = dirname(current)
    if (parent === current) break
    rest.unshift(basename(current))
    current = parent
  }
  return join(realpathSync(current), ...rest)
}

function isInside(child, parent) {
  const rel = relative(parent, child)
  return rel === '' || (!rel.startsWith('..') && !isAbsolute(rel))
}

export function fenceFor(content) {
  let longest = 0
  for (const match of String(content).matchAll(/`+/g)) longest = Math.max(longest, match[0].length)
  return '`'.repeat(Math.max(3, longest + 1))
}

function fenced(content, lang) {
  const fence = fenceFor(content)
  const body = content.endsWith('\n') ? content : `${content}\n`
  return `${fence}${lang}\n${body}${fence}`
}

export function sanitizeBranch(branch) {
  const cleaned = String(branch || '')
    .replace(/[^A-Za-z0-9._-]+/g, '-')
    .replace(/^-+|-+$/g, '')
  return cleaned || 'detached'
}

const TEST_FILE_RE = /(?:_test\.go|\.(?:test|spec)\.(?:ts|tsx|js|jsx|mjs|cjs)|(?:^|\/)(?:test_[^/]+|[^/]+_test)\.py)$/i
const CODE_FILE_RE = /\.(?:go|ts|tsx|js|jsx|mjs|cjs|py)$/i
const ASSERTION_RE = /\b(?:assert|require)\.[A-Z]\w*\s*\(|\bexpect\s*\(|\bt\.(?:Error|Errorf|Fatal|Fatalf|Fail|FailNow)\s*\(|\bself\.assert[A-Z]\w*\s*\(|\bassert\.(?:equal|deepEqual|strictEqual|ok|match|throws|rejects)\s*\(/
const STRONG_ASSERTION_RE = /\b(?:assert|require)\.(?:Equal|StrictEqual|EqualValues|JSONEq|Exact|DeepEqual)\s*\(|\.(?:toBe|toEqual|toStrictEqual)\s*\(|\bself\.assert(?:Equal|DictEqual|ListEqual|SetEqual)\s*\(|\bassert\.(?:equal|deepEqual|strictEqual)\s*\(/
const WEAK_ASSERTION_RE = /\b(?:assert|require)\.(?:NotNil|NotEmpty|NotZero|True)\s*\(|\.(?:toBeDefined|toBeTruthy)\s*\(|\bself\.assert(?:True|IsNotNone)\s*\(/
const SKIP_MARKER_RE = /\b(?:Skip|Skipf|SkipNow)\s*\(|\b(?:it|test|describe)\.(?:skip|todo|skipIf)\s*\(|\b(?:xit|xtest|xdescribe)\s*\(|\bpytest\.mark\.skip\b|\bunittest\.skip\b|\bpytest\.skip\s*\(/
const GO_SUPPRESSION_RE = /(?:\/\/|\/\*|\*|^)\s*nolint\b/
const JS_SUPPRESSION_RE = /(?:^|\/\/|\/\*|\*)\s*(?:eslint|oxlint)-disable(?:-next-line|-line)?\b|(?:^|\/\/|\/\*|\*)\s*@ts-(?:ignore|expect-error|nocheck)\b/
const PY_SUPPRESSION_RE = /#\s*(?:noqa|type:\s*ignore)\b/

function isTestFile(filePath) {
  return TEST_FILE_RE.test(String(filePath || '').replaceAll('\\', '/'))
}

function isGateFile(filePath) {
  const p = String(filePath || '').replaceAll('\\', '/')
  return (
    p.startsWith('.github/workflows/') ||
    p.startsWith('.github/actions/') ||
    p.startsWith('.githooks/') ||
    p === '.gitleaks.toml' ||
    p.startsWith('scripts/ops/guard-') ||
    p.startsWith('scripts/ops/check-') ||
    p.startsWith('scripts/ops/ci-scope') ||
    p.startsWith('scripts/ops/review-packet') ||
    p.startsWith('scripts/ops/pr-enqueue') ||
    p.startsWith('scripts/ops/pr-wait') ||
    p.startsWith('scripts/ops/required-pr-checks') ||
    p.startsWith('scripts/ops/cli-release-guard') ||
    p.startsWith('scripts/ops/backend-ci') ||
    p.startsWith('scripts/ops/frontend-ci') ||
    p === 'scripts/ops/worktree.sh' ||
    p === 'scripts/ops/go-layer-deps-baseline.json' ||
    /^scripts\/ops\/.*baseline/i.test(p)
  )
}

function suppressionPatternFor(filePath) {
  if (filePath.endsWith('.go')) return GO_SUPPRESSION_RE
  if (filePath.endsWith('.py')) return PY_SUPPRESSION_RE
  return JS_SUPPRESSION_RE
}

function unquoteGitPath(rawPath) {
  return String(rawPath || '').replace(/^"|"$/g, '')
}

export function analyzeReviewRisks({ files = [], diff = '', fileContents = new Map() } = {}) {
  const gateFiles = []
  const deletedTestFiles = []
  const statusByPath = new Map()

  for (const entry of files) {
    const [status = '', ...paths] = entry
    const primaryPath = paths[paths.length - 1] || paths[0] || ''
    statusByPath.set(primaryPath, status)
    if (paths.some((p) => isGateFile(p))) {
      gateFiles.push(primaryPath)
    }
    if (status.startsWith('D') && paths[0] && isTestFile(paths[0])) {
      deletedTestFiles.push(paths[0])
    } else if (status.startsWith('R') && paths[0] && paths[1] && isTestFile(paths[0]) && !isTestFile(paths[1])) {
      deletedTestFiles.push(`${paths[0]} -> ${paths[1]}`)
    }
  }

  const removedAssertionsByFile = new Map()
  const suspectedWeakenings = []
  const addedSkips = []
  const addedSuppressions = []
  const lineCtxCache = new Map()

  const lineInfoFor = (file, lineNo, fallbackText) => {
    if (fileContents.has(file)) {
      if (!lineCtxCache.has(file)) {
        lineCtxCache.set(file, scanFileLines(file, fileContents.get(file)))
      }
      const arr = lineCtxCache.get(file)
      if (lineNo >= 1 && lineNo <= arr.length) return arr[lineNo - 1]
    }
    return scanFileLines(file, fallbackText)[0]
  }

  let currentFile = ''
  let newLineNo = 0
  let remainingOld = 0
  let remainingNew = 0
  let inHunk = false
  let hunkRemovedStrong = 0
  let hunkAddedStrong = 0
  let hunkAddedWeak = 0
  let hunkFirstWeakLine = 0

  const flushHunk = () => {
    if (
      currentFile &&
      isTestFile(currentFile) &&
      !(statusByPath.get(currentFile) || '').startsWith('A') &&
      hunkRemovedStrong > 0 &&
      hunkAddedStrong < hunkRemovedStrong &&
      hunkAddedWeak > 0
    ) {
      suspectedWeakenings.push({
        file: currentFile,
        line: hunkFirstWeakLine || newLineNo || 1,
        removedStrong: hunkRemovedStrong,
        addedStrong: hunkAddedStrong,
        addedWeak: hunkAddedWeak,
      })
    }
    hunkRemovedStrong = 0
    hunkAddedStrong = 0
    hunkAddedWeak = 0
    hunkFirstWeakLine = 0
  }

  for (const rawLine of String(diff || '').split('\n')) {
    if (!inHunk && rawLine.startsWith('diff --git ')) {
      flushHunk()
      const match = rawLine.match(/^diff --git a\/(.+?) b\/(.+)$/)
      currentFile = match ? unquoteGitPath(match[2]) : ''
      newLineNo = 0
      continue
    }
    if (!inHunk && rawLine.startsWith('@@ ')) {
      flushHunk()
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

    const fileStatus = statusByPath.get(currentFile) || ''
    const isModifiedExistingTest = isTestFile(currentFile) && !fileStatus.startsWith('A') && !fileStatus.startsWith('D')

    if (rawLine.startsWith('-')) {
      const content = rawLine.slice(1)
      remainingOld = Math.max(0, remainingOld - 1)
      if (isModifiedExistingTest) {
        const codeOnly = scanFileLines(currentFile, content)[0].codeNoStrings
        if (ASSERTION_RE.test(codeOnly)) {
          removedAssertionsByFile.set(currentFile, (removedAssertionsByFile.get(currentFile) || 0) + 1)
        }
        if (STRONG_ASSERTION_RE.test(codeOnly)) {
          hunkRemovedStrong += 1
        }
      }
    } else if (rawLine.startsWith('+')) {
      const content = rawLine.slice(1)
      const lineNo = newLineNo
      newLineNo += 1
      remainingNew = Math.max(0, remainingNew - 1)
      const needInfo = isTestFile(currentFile) || CODE_FILE_RE.test(currentFile)
      const info = needInfo ? lineInfoFor(currentFile, lineNo, content) : null
      if (isModifiedExistingTest && info) {
        if (STRONG_ASSERTION_RE.test(info.codeNoStrings)) hunkAddedStrong += 1
        if (WEAK_ASSERTION_RE.test(info.codeNoStrings)) {
          hunkAddedWeak += 1
          if (!hunkFirstWeakLine) hunkFirstWeakLine = lineNo
        }
      }
      if (isTestFile(currentFile) && info && SKIP_MARKER_RE.test(info.codeNoStrings)) {
        addedSkips.push({ file: currentFile, line: lineNo, snippet: content.trim().slice(0, 100) })
      }
      if (CODE_FILE_RE.test(currentFile) && !isGeneratedFile(currentFile, fileContents.get(currentFile) || '')) {
        if (info?.commentText && suppressionPatternFor(currentFile).test(info.commentText)) {
          addedSuppressions.push({ file: currentFile, line: lineNo, snippet: info.commentText.trim().slice(0, 100) })
        }
      }
    } else if (rawLine.startsWith(' ')) {
      newLineNo += 1
      remainingOld = Math.max(0, remainingOld - 1)
      remainingNew = Math.max(0, remainingNew - 1)
    } else if (rawLine.startsWith('\\')) {
      continue
    }

    if (remainingOld === 0 && remainingNew === 0) {
      flushHunk()
      inHunk = false
    }
  }
  flushHunk()

  const removedList = [...removedAssertionsByFile.entries()].map(([file, count]) => ({ file, count }))
  const hasHighRisk =
    gateFiles.length > 0 ||
    deletedTestFiles.length > 0 ||
    removedList.length > 0 ||
    suspectedWeakenings.length > 0 ||
    addedSkips.length > 0 ||
    addedSuppressions.length > 0

  return {
    gateFiles: [...new Set(gateFiles)],
    deletedTestFiles: [...new Set(deletedTestFiles)],
    removedAssertionsByFile: removedList,
    suspectedWeakenings,
    addedSkips,
    addedSuppressions,
    hasHighRisk,
  }
}

function formatRiskSummary(risks) {
  if (!risks.hasHighRisk) {
    return ['- 未命中门禁文件变动、既有断言删改、新增跳过或检查屏蔽信号。']
  }
  const lines = []
  const cap = (items, fmt) => {
    const shown = items.slice(0, 10).map(fmt)
    if (items.length > 10) shown.push(`另有 ${items.length - 10} 处`)
    return shown.join('、')
  }
  if (risks.gateFiles.length > 0) {
    lines.push(
      `- **[门禁与工作流变动]** 触及 ${cap(risks.gateFiles, (f) => `\`${f}\``)}：单维护者模式下请逐行核验是否存在放宽阈值、跳过检查或静默绕过。`,
    )
  }
  if (risks.deletedTestFiles.length > 0) {
    lines.push(`- **[删除既有测试文件]** ${cap(risks.deletedTestFiles, (f) => `\`${f}\``)}`)
  }
  if (risks.removedAssertionsByFile.length > 0) {
    lines.push(
      `- **[既有断言删改]** ${cap(risks.removedAssertionsByFile, (item) => `\`${item.file}\`（删除 ${item.count} 行断言）`)}`,
    )
  }
  if (risks.suspectedWeakenings.length > 0) {
    lines.push(
      `- **[疑似强断言转弱断言]** ${cap(risks.suspectedWeakenings, (item) => `\`${item.file}:${item.line}\`（强断言 ${item.removedStrong}->${item.addedStrong}，新增弱断言 ${item.addedWeak}）`)}`,
    )
  }
  if (risks.addedSkips.length > 0) {
    lines.push(`- **[新增测试跳过标记]** ${cap(risks.addedSkips, (item) => `\`${item.file}:${item.line}\``)}`)
  }
  if (risks.addedSuppressions.length > 0) {
    lines.push(`- **[新增检查屏蔽注释]** ${cap(risks.addedSuppressions, (item) => `\`${item.file}:${item.line}\``)}`)
  }
  return lines
}

export function collectGitState({ cwd, base }) {
  const top = git(cwd, ['rev-parse', '--show-toplevel'])
  if (top.status !== 0) throw new ReviewPacketError(`当前目录不是 git 仓库：${cwd}`)
  const root = realpathSync(top.stdout.trim())
  const commonRaw = gitOk(root, ['rev-parse', '--path-format=absolute', '--git-common-dir'], '无法解析仓库主目录').trim()
  const commonReal = realpathSync(commonRaw)
  const repoRoot = basename(commonReal) === '.git' ? dirname(commonReal) : root
  const dirty = gitOk(root, ['status', '--porcelain', '--untracked-files=normal'], '无法读取工作区状态').trimEnd()
  if (dirty) {
    throw new ReviewPacketError(`工作区存在未提交或未忽略改动，评审包必须绑定清洁提交；请先提交或清理：\n${dirty}`)
  }
  const headSha = gitOk(root, ['rev-parse', '--verify', 'HEAD^{commit}'], '无法解析 HEAD').trim()
  const baseSha = gitOk(root, ['rev-parse', '--verify', `${base}^{commit}`], `无法解析 base：${base}`).trim()
  const baseDate = gitOk(root, ['show', '-s', '--format=%cI', baseSha], `无法读取 base 提交时间：${base}`).trim()
  const mergeBase = gitOk(root, ['merge-base', baseSha, headSha], `无法计算 ${base} 与 HEAD 的 merge-base`).trim()
  const branchRaw = gitOk(root, ['rev-parse', '--abbrev-ref', 'HEAD'], '无法读取当前分支').trim()
  const branch = branchRaw === 'HEAD' ? 'detached' : branchRaw
  const range = `${mergeBase}...${headSha}`
  const diff = gitOk(root, ['diff', '--no-color', '--no-ext-diff', '-M', range], '无法生成 diff')
  if (diff.trim() === '') {
    throw new ReviewPacketError(`diff 为空：HEAD ${headSha.slice(0, 12)} 相对 ${base} 的 merge-base 没有已提交改动`)
  }
  const files = gitOk(root, ['diff', '--no-color', '--no-ext-diff', '-M', '--name-status', range], '无法生成改动文件清单')
    .split('\n')
    .filter(Boolean)
    .map((line) => line.split('\t'))
  const fileContents = new Map()
  for (const [status = '', ...paths] of files) {
    if (status.startsWith('D')) continue
    const target = paths[paths.length - 1]
    if (!target || (!isTestFile(target) && !CODE_FILE_RE.test(target))) continue
    const blob = git(root, ['show', `${headSha}:${target}`])
    if (blob.status === 0) fileContents.set(target, blob.stdout)
  }
  return { root, repoRoot, branch, base, baseSha, baseDate, mergeBase, headSha, diff, files, fileContents }
}

export function buildPacket({ state, taskInputs, evidence, generatedAt }) {
  const fileLines = state.files.map(([status, ...paths]) => `  - ${status} \`${paths.join('` -> `')}\``)
  const riskLines = formatRiskSummary(
    analyzeReviewRisks({ files: state.files, diff: state.diff, fileContents: state.fileContents }),
  )
  const taskBlocks = taskInputs.map(
    (item) => `### ${item.title}：\`${item.name}\`\n\n${fenced(item.text, 'markdown')}`,
  )
  const evidenceBlocks = evidence.map(
    (item, index) => `### 证据 ${index + 1}：\`${item.name}\`\n\n${fenced(item.text, 'text')}`,
  )
  return [
    `# 评审包 | ${state.branch} @ ${state.headSha.slice(0, 12)}`,
    '',
    `- base: \`${state.base}\`（\`${state.baseSha}\`）`,
    `- base 提交时间: ${state.baseDate}`,
    `- merge-base: \`${state.mergeBase}\``,
    `- head: \`${state.headSha}\``,
    `- 分支: \`${state.branch}\``,
    `- 生成日期: ${generatedAt}`,
    `- 任务输入: ${taskInputs.map((item) => `\`${item.name}\``).join('、')}`,
    `- 改动文件（${state.files.length}）:`,
    ...fileLines,
    '',
    '## 高危变动摘要（测试与门禁）',
    '',
    ...riskLines,
    '',
    '## 需求与 PR 输入',
    '',
    taskBlocks.join('\n\n'),
    '',
    '## 改动（diff）',
    '',
    fenced(state.diff, 'diff'),
    '',
    '## 测试证据（原文）',
    '',
    evidenceBlocks.join('\n\n'),
    '',
    '## 评审要求',
    '',
    '- 你在全新上下文中评审，只依据本包的需求/PR 正文、已提交 diff 与真实测试证据，不得索取或参考作者的对话、计划或自我评估。',
    '- 按 `AGENTS.md`、`.agents/rules/development-workflow.md`、`.agents/rules/lessons.md` 与公开仓边界核对：未验证假设、遗漏需求、测试是否真正命中需求、跨 diff 调用方波及、真实负载与安全边界、文档影响及公开仓红线。',
    '- 若 `## 高危变动摘要（测试与门禁）` 命中任意信号，在给出 `verdict: PASS` 前必须逐项显式核销（确认未放宽门禁阈值、未留静默绕过、断言语义未变弱且跳过或屏蔽均有充分理由）。',
    '- 若有发现，必须按「问题 / 位置（文件:行）/ 证据 / 不修后果 / 严重度（阻断 | 建议 | 细节）/ 对应需求」结构输出；通过时也要写明核对过的文件与验证依据。',
    '- 返回结论时必须明确写出 `headSha: ' + state.headSha + '` 与 `verdict: PASS` 或 `verdict: BLOCK`（若出现新提交，旧结论自动失效，须基于新 head 重新评审）。',
    '',
  ].join('\n')
}

function displayName(path, root) {
  const real = realpathLoose(path)
  return isInside(real, root) ? relative(root, real) : basename(real)
}

export function createReviewPacket({
  cwd = process.cwd(),
  request = null,
  prBody = null,
  evidence = [],
  base = DEFAULT_BASE,
  outDir = DEFAULT_OUT_DIR,
  now = new Date(),
}) {
  if (!request && !prBody) {
    throw new ReviewPacketError(`请提供 --request 或 --pr-body 中的至少一项。${USAGE}`)
  }
  if (!Array.isArray(evidence) || evidence.length === 0) {
    throw new ReviewPacketError(`缺少 --evidence：评审包必须附真实测试证据。${USAGE}`)
  }

  const taskItems = []
  if (request) {
    const path = resolve(cwd, request)
    taskItems.push({ path, title: '需求输入', text: readRequiredText(path, '需求文件') })
  }
  if (prBody) {
    const path = resolve(cwd, prBody)
    taskItems.push({ path, title: 'PR 正文', text: readRequiredText(path, 'PR 正文文件') })
  }
  const evidenceItems = evidence.map((item) => {
    const path = resolve(cwd, item)
    return { path, text: readRequiredText(path, '测试证据文件') }
  })

  const state = collectGitState({ cwd, base })
  const taskInputs = taskItems.map((item) => ({
    title: item.title,
    name: displayName(item.path, state.root),
    text: item.text,
  }))
  const evidenceInputs = evidenceItems.map((item) => ({
    name: displayName(item.path, state.root),
    text: item.text,
  }))

  const headPrefix = state.headSha.slice(0, HEAD_BINDING_PREFIX)
  const unbound = evidenceInputs.filter((item) => !item.text.includes(headPrefix)).map((item) => item.name)
  if (unbound.length > 0) {
    throw new ReviewPacketError(`证据未绑定当前 head（请在证据中记录 git rev-parse HEAD）：${unbound.join('、')} 缺少 ${headPrefix}`)
  }

  const inputFindings = findSecrets([...taskInputs, ...evidenceInputs], { includeBoundary: true })
  const diffFindings = findSecrets([{ name: 'git diff', text: state.diff }], { includeBoundary: false })
  const allFindings = [...inputFindings, ...diffFindings]
  if (allFindings.length > 0) {
    throw new ReviewPacketError(`输入或 diff 命中密钥或公开仓红线，拒绝生成评审包：\n${allFindings.join('\n')}`)
  }

  const outReal = realpathLoose(resolve(cwd, outDir))
  if (isInside(outReal, state.repoRoot || state.root)) {
    throw new ReviewPacketError(`--out-dir 不能位于仓库内：${outReal}`)
  }

  const markdown = buildPacket({
    state,
    taskInputs,
    evidence: evidenceInputs,
    generatedAt: now.toISOString().slice(0, 10),
  })

  mkdirSync(outReal, { recursive: true, mode: 0o700 })
  if (outReal === realpathLoose(DEFAULT_OUT_DIR)) chmodSync(outReal, 0o700)
  const hash8 = inputHash({ baseSha: state.baseSha, taskInputs, evidence: evidenceInputs })
  const outPath = join(outReal, `${sanitizeBranch(state.branch)}-${state.headSha.slice(0, 12)}-${hash8}.md`)
  writeFileSync(outPath, markdown, { mode: 0o600 })
  chmodSync(outPath, 0o600)
  return outPath
}

export function main(argv = process.argv.slice(2), { stdout = process.stdout, stderr = process.stderr, cwd = process.cwd() } = {}) {
  try {
    const options = parseArgs(argv)
    const outPath = createReviewPacket({ cwd, ...options })
    stdout.write(`${outPath}\n`)
    return 0
  } catch (error) {
    const reason = error instanceof ReviewPacketError ? error.message : error?.stack || String(error)
    stderr.write(`[review-packet] ${reason}\n`)
    return 1
  }
}

if (
  process.argv[1] &&
  existsSync(process.argv[1]) &&
  realpathSync(process.argv[1]) === realpathSync(fileURLToPath(import.meta.url))
) {
  process.exitCode = main()
}
