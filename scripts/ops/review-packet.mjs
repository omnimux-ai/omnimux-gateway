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
  return { root, repoRoot, branch, base, baseSha, baseDate, mergeBase, headSha, diff, files }
}

export function buildPacket({ state, taskInputs, evidence, generatedAt }) {
  const fileLines = state.files.map(([status, ...paths]) => `  - ${status} \`${paths.join('` -> `')}\``)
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
