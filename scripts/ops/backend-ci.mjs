#!/usr/bin/env node
/**
 * scripts/ops/backend-ci.mjs
 *
 * Shards slow Go backend test packages across parallel CI jobs and verifies
 * complete, disjoint coverage across all root packages, extra Go modules, and
 * sharded package tests before the canonical aggregate gate passes.
 */

import { spawn, spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import {
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  realpathSync,
  writeFileSync,
} from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { createInterface } from 'node:readline'
import { fileURLToPath } from 'node:url'

export const SCHEMA_VERSION = 1
export const EXTRA_MODULES = ['relaykit', 'tokenkit', 'services/inspiration']
export const DEFAULT_MAX_REGEX_BYTES = 32768
export const DEFAULT_WEIGHTS_PATH = resolve(
  dirname(fileURLToPath(import.meta.url)),
  'backend-ci-weights.json',
)

const FULL_SHA = /^[0-9a-f]{40}$/i
const REL_PKG = /^\.\/[A-Za-z0-9._-]+(?:\/[A-Za-z0-9._-]+)*$/
const SHARD_SPEC = /^([1-9]\d*)\/([1-9]\d*)$/
const TEST_NAME = /^(Test|Example|Fuzz)[^\s/]+$/
const OK_SUMMARY_LINE = /^ok(?:\s|$)/
const MAX_TAIL_LINES = 200
const MAX_PER_TEST_LINES = 400
const DEFAULT_REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '../..')

function canonicalize(value) {
  if (Array.isArray(value)) return value.map(canonicalize)
  if (value && typeof value === 'object') {
    const out = {}
    for (const key of Object.keys(value).sort()) {
      out[key] = canonicalize(value[key])
    }
    return out
  }
  return value
}

export function sha256Json(value) {
  return createHash('sha256')
    .update(JSON.stringify(canonicalize(value)), 'utf8')
    .digest('hex')
}

export function normalizePkg(raw) {
  const value = String(raw ?? '').trim()
  if (!REL_PKG.test(value)) {
    throw new Error(`Invalid relative Go package path: ${JSON.stringify(raw)}`)
  }
  const segments = value.split('/')
  if (segments.some((seg) => seg === '..')) {
    throw new Error(`Package path must not traverse parents: ${JSON.stringify(raw)}`)
  }
  return value
}

export function pkgSlug(pkg) {
  return normalizePkg(pkg).slice(2).replaceAll('/', '__')
}

export function parseShardSpec(raw) {
  const match = SHARD_SPEC.exec(String(raw ?? '').trim())
  if (!match) {
    throw new Error(`Invalid shard spec (expected k/N): ${JSON.stringify(raw)}`)
  }
  const index = Number(match[1])
  const total = Number(match[2])
  if (!Number.isSafeInteger(index) || !Number.isSafeInteger(total) || total < 2 || index < 1 || index > total) {
    throw new Error(`Shard spec out of range (require 1 <= k <= N and N >= 2): ${JSON.stringify(raw)}`)
  }
  return { index, total }
}

export function parseExpectSpec(raw) {
  const text = String(raw ?? '').trim()
  const sep = text.lastIndexOf(':')
  if (sep <= 0 || sep === text.length - 1) {
    throw new Error(`Invalid expect spec (expected ./pkg:N): ${JSON.stringify(raw)}`)
  }
  const pkg = normalizePkg(text.slice(0, sep))
  const totalText = text.slice(sep + 1)
  if (!/^[1-9]\d*$/.test(totalText)) {
    throw new Error(`Invalid expected shard count in ${JSON.stringify(raw)}`)
  }
  const total = Number(totalText)
  if (!Number.isSafeInteger(total) || total < 2) {
    throw new Error(`Expected shard count must be >= 2 in ${JSON.stringify(raw)}`)
  }
  return { pkg, total }
}

export function loadWeights(weightsPath = DEFAULT_WEIGHTS_PATH) {
  if (!existsSync(weightsPath)) {
    throw new Error(`Weights file not found: ${weightsPath}`)
  }
  let config
  try {
    config = JSON.parse(readFileSync(weightsPath, 'utf8'))
  } catch (error) {
    throw new Error(`Failed to parse weights file ${weightsPath}: ${error.message}`)
  }
  if (!config || typeof config !== 'object' || Array.isArray(config)) {
    throw new Error(`Weights file must be a JSON object: ${weightsPath}`)
  }
  if (config.schema_version !== SCHEMA_VERSION) {
    throw new Error(`Unsupported weights schema_version: ${config.schema_version}`)
  }
  if (!Number.isInteger(config.default_weight_ms) || config.default_weight_ms <= 0) {
    throw new Error(`Invalid default_weight_ms: ${config.default_weight_ms}`)
  }
  if (!config.packages || typeof config.packages !== 'object' || Array.isArray(config.packages)) {
    throw new Error('Weights file must declare a packages object')
  }
  const normalizedPackages = {}
  for (const [rawPkg, entries] of Object.entries(config.packages)) {
    const pkg = normalizePkg(rawPkg)
    if (!entries || typeof entries !== 'object' || Array.isArray(entries)) {
      throw new Error(`Weights entry for ${pkg} must be an object`)
    }
    const cleanEntries = {}
    for (const [testName, weight] of Object.entries(entries)) {
      if (!TEST_NAME.test(testName)) {
        throw new Error(`Invalid test name in weights for ${pkg}: ${JSON.stringify(testName)}`)
      }
      if (typeof weight !== 'number' || !Number.isFinite(weight) || weight <= 0) {
        throw new Error(`Invalid weight for ${pkg} ${testName}: ${JSON.stringify(weight)}`)
      }
      cleanEntries[testName] = weight
    }
    normalizedPackages[pkg] = cleanEntries
  }
  const normalizedConfig = {
    schema_version: SCHEMA_VERSION,
    default_weight_ms: config.default_weight_ms,
    packages: normalizedPackages,
  }
  return { config: normalizedConfig, sha256: sha256Json(normalizedConfig) }
}

export function parseTestList(stdout) {
  const seen = new Set()
  const tests = []
  const lines = String(stdout ?? '').split(/\r?\n/)
  for (const rawLine of lines) {
    const line = rawLine.trim()
    if (!line || OK_SUMMARY_LINE.test(line)) continue
    if (!TEST_NAME.test(line)) {
      throw new Error(`Unexpected go test -list output line: ${JSON.stringify(rawLine)}`)
    }
    if (seen.has(line)) {
      throw new Error(`Duplicate test name in go test -list output: ${line}`)
    }
    seen.add(line)
    tests.push(line)
  }
  if (tests.length === 0) {
    throw new Error('go test -list returned zero tests')
  }
  return tests.sort()
}

function isSortedUniqueStrings(list) {
  if (!Array.isArray(list) || !list.every((item) => typeof item === 'string' && item.length > 0)) {
    return false
  }
  for (let i = 1; i < list.length; i += 1) {
    if (list[i - 1] >= list[i]) return false
  }
  return true
}

function arraysEqual(left, right) {
  return (
    Array.isArray(left) &&
    Array.isArray(right) &&
    left.length === right.length &&
    left.every((item, idx) => item === right[idx])
  )
}

export function partitionTests(inventory, total, pkgWeights = {}, defaultWeightMs = 100) {
  if (!Array.isArray(inventory) || inventory.length === 0 || !isSortedUniqueStrings(inventory)) {
    throw new Error('partitionTests requires a non-empty sorted unique inventory')
  }
  if (!Number.isSafeInteger(total) || total < 2) {
    throw new Error(`partitionTests requires total >= 2, got ${total}`)
  }
  if (typeof defaultWeightMs !== 'number' || !Number.isFinite(defaultWeightMs) || defaultWeightMs <= 0) {
    throw new Error(`partitionTests requires positive defaultWeightMs, got ${defaultWeightMs}`)
  }

  const weightOf = (name) => {
    if (Object.hasOwn(pkgWeights, name)) {
      const value = pkgWeights[name]
      if (typeof value === 'number' && Number.isFinite(value) && value > 0) return value
    }
    return defaultWeightMs
  }

  const ordered = [...inventory].sort((a, b) => {
    const diff = weightOf(b) - weightOf(a)
    if (diff !== 0) return diff
    return a < b ? -1 : a > b ? 1 : 0
  })

  const assignments = Array.from({ length: total }, () => [])
  const estimatedLoadsMs = Array(total).fill(0)

  for (const name of ordered) {
    let target = 0
    for (let i = 1; i < total; i += 1) {
      if (estimatedLoadsMs[i] < estimatedLoadsMs[target]) target = i
    }
    assignments[target].push(name)
    estimatedLoadsMs[target] += weightOf(name)
  }

  for (const group of assignments) group.sort()

  const partitionSha256 = sha256Json({
    schema_version: SCHEMA_VERSION,
    algorithm: 'lpt-v1',
    total,
    inventory_sha256: sha256Json(inventory),
    assignments,
  })

  return { assignments, estimatedLoadsMs, partitionSha256 }
}

function escapeRegex(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

export function chunkTestNames(names, maxRegexBytes = DEFAULT_MAX_REGEX_BYTES) {
  if (!Array.isArray(names) || names.length === 0) {
    throw new Error('chunkTestNames requires at least one test name')
  }
  if (!Number.isSafeInteger(maxRegexBytes) || maxRegexBytes < 8) {
    throw new Error(`Invalid maxRegexBytes: ${maxRegexBytes}`)
  }

  const chunks = []
  let currentNames = []
  let currentEscaped = []
  let currentBytes = 4 // "^(" + ")$"

  for (const name of names) {
    const escaped = escapeRegex(name)
    const escapedBytes = Buffer.byteLength(escaped, 'utf8')
    const singleBytes = 4 + escapedBytes
    if (singleBytes > maxRegexBytes) {
      throw new Error(
        `Single test name exceeds maxRegexBytes (${singleBytes} > ${maxRegexBytes}): ${name}`,
      )
    }
    const extraBytes = currentNames.length === 0 ? escapedBytes : 1 + escapedBytes
    if (currentNames.length > 0 && currentBytes + extraBytes > maxRegexBytes) {
      chunks.push({ names: currentNames, regex: `^(${currentEscaped.join('|')})$` })
      currentNames = [name]
      currentEscaped = [escaped]
      currentBytes = singleBytes
    } else {
      currentNames.push(name)
      currentEscaped.push(escaped)
      currentBytes += extraBytes
    }
  }
  if (currentNames.length > 0) {
    chunks.push({ names: currentNames, regex: `^(${currentEscaped.join('|')})$` })
  }
  return chunks
}

export function createGoTestJsonCollector({ onFailureOutput } = {}) {
  const executed = new Map()
  const elapsedSec = new Map()
  const failedTests = new Set()
  const outputBuffers = new Map()
  const tailLines = []
  let failedEvents = 0
  let parseErrors = 0

  const pushTail = (line) => {
    tailLines.push(line)
    if (tailLines.length > MAX_TAIL_LINES) tailLines.shift()
  }

  const pushTestOutput = (key, text) => {
    let lines = outputBuffers.get(key)
    if (!lines) {
      lines = []
      outputBuffers.set(key, lines)
    }
    lines.push(text)
    if (lines.length > MAX_PER_TEST_LINES) lines.shift()
  }

  const flushFailureOutput = (key) => {
    const lines = outputBuffers.get(key)
    if (!lines || lines.length === 0) return
    outputBuffers.delete(key)
    if (onFailureOutput) onFailureOutput(lines.join(''))
  }

  const feedLine = (rawLine) => {
    if (!rawLine || !rawLine.trim()) return
    let ev
    try {
      ev = JSON.parse(rawLine)
    } catch {
      parseErrors += 1
      pushTail(`[non-json] ${rawLine}\n`)
      return
    }
    if (!ev || typeof ev !== 'object' || Array.isArray(ev)) {
      parseErrors += 1
      pushTail(`[non-object-json] ${rawLine}\n`)
      return
    }

    const action = ev.Action
    const testName = typeof ev.Test === 'string' ? ev.Test : ''
    const isTopLevel = testName.length > 0 && !testName.includes('/')

    if (typeof ev.Output === 'string') {
      pushTail(ev.Output)
      if (testName) pushTestOutput(testName, ev.Output)
    }

    if (action === 'fail' || action === 'build-fail') {
      failedEvents += 1
      const failKey = testName || (action === 'build-fail' ? '<build>' : '<package>')
      failedTests.add(failKey)
      if (isTopLevel) {
        executed.set(testName, 'fail')
        if (typeof ev.Elapsed === 'number') elapsedSec.set(testName, ev.Elapsed)
      }
      if (testName) flushFailureOutput(testName)
      return
    }

    if (action === 'pass' || action === 'skip') {
      if (testName) outputBuffers.delete(testName)
      if (isTopLevel) {
        if (executed.get(testName) !== 'fail') {
          executed.set(testName, action)
        }
        if (typeof ev.Elapsed === 'number') elapsedSec.set(testName, ev.Elapsed)
      }
    }
  }

  const finalize = () => ({
    executed,
    elapsedSec,
    failedEvents,
    failedTests: [...failedTests].sort(),
    parseErrors,
    tailLines: [...tailLines],
  })

  return { feedLine, finalize }
}

export function verifySourceCommit(source, repoRoot = DEFAULT_REPO_ROOT, runSync = spawnSync) {
  const normalized = String(source ?? '').trim().toLowerCase()
  if (!FULL_SHA.test(normalized)) {
    throw new Error(`Expected a 40-character commit SHA, got ${JSON.stringify(source)}`)
  }
  const head = runSync('git', ['rev-parse', 'HEAD'], {
    cwd: repoRoot,
    encoding: 'utf8',
    timeout: 30_000,
  })
  if (head.error || head.status !== 0) {
    throw new Error(`Failed to resolve git HEAD in ${repoRoot}: ${head.stderr || head.error?.message || head.status}`)
  }
  const actual = String(head.stdout || '').trim().toLowerCase()
  if (actual !== normalized) {
    throw new Error(`Checkout HEAD (${actual}) does not match requested source (${normalized})`)
  }
  return normalized
}

function writeJsonFile(filePath, value) {
  mkdirSync(dirname(filePath), { recursive: true })
  writeFileSync(filePath, `${JSON.stringify(value, null, 2)}\n`, 'utf8')
}

function runCommandStreaming(command, args, { cwd, env, onLine }) {
  return new Promise((resolvePromise) => {
    const child = spawn(command, args, {
      cwd,
      env,
      stdio: ['ignore', 'pipe', 'inherit'],
    })
    let settled = false
    let exitCode = null
    let exitSignal = null
    let spawnError = null
    let childClosed = false
    let rlClosed = false

    const finish = () => {
      if (settled || !childClosed || !rlClosed) return
      settled = true
      resolvePromise({ exitCode, exitSignal, spawnError })
    }

    const rl = createInterface({ input: child.stdout, crlfDelay: Infinity })
    rl.on('line', onLine)
    rl.once('close', () => {
      rlClosed = true
      finish()
    })

    child.once('error', (error) => {
      spawnError = error
      rl.close()
      childClosed = true
      rlClosed = true
      if (!settled) {
        settled = true
        resolvePromise({ exitCode: 1, exitSignal: null, spawnError })
      }
    })
    child.once('close', (code, signal) => {
      exitCode = code
      exitSignal = signal
      childClosed = true
      finish()
    })
  })
}

function runCheckedCommand(command, args, { cwd, env }) {
  const result = spawnSync(command, args, {
    cwd,
    env,
    stdio: 'inherit',
  })
  if (result.error) {
    throw new Error(`${command} ${args.join(' ')} failed to spawn: ${result.error.message}`)
  }
  if (result.status !== 0) {
    const detail = result.signal ? `signal ${result.signal}` : `exit code ${result.status}`
    throw new Error(`${command} ${args.join(' ')} failed with ${detail}`)
  }
}

function parseSubcommandArgs(argv) {
  const subcommand = argv[0]
  if (!subcommand) {
    throw new Error('Missing subcommand (expected run-fast, run-shard, or aggregate)')
  }
  const options = {
    excludes: [],
    expects: [],
    pkg: '',
    shard: '',
    source: '',
    outputDir: '',
    artifacts: '',
    weights: DEFAULT_WEIGHTS_PATH,
    requireFast: false,
  }
  for (let i = 1; i < argv.length; i += 1) {
    const arg = argv[i]
    const next = () => {
      if (argv[i + 1] === undefined) throw new Error(`Missing value for ${arg}`)
      i += 1
      return argv[i]
    }
    if (arg === '--exclude') options.excludes.push(next())
    else if (arg === '--expect') options.expects.push(next())
    else if (arg === '--pkg') options.pkg = next()
    else if (arg === '--shard') options.shard = next()
    else if (arg === '--source') options.source = next()
    else if (arg === '--output-dir') options.outputDir = next()
    else if (arg === '--artifacts') options.artifacts = next()
    else if (arg === '--weights') options.weights = next()
    else if (arg === '--require-fast') options.requireFast = true
    else throw new Error(`Unknown argument: ${arg}`)
  }
  return { subcommand, options }
}

function runFast(options, repoRoot = DEFAULT_REPO_ROOT) {
  if (!options.outputDir) throw new Error('--output-dir is required for run-fast')
  if (options.excludes.length === 0) throw new Error('At least one --exclude package is required for run-fast')
  const startedAt = Date.now()
  const goEnv = { ...process.env, GOWORK: 'off' }
  const outputPath = join(resolve(options.outputDir), 'fast.json')
  const manifest = {
    schema_version: SCHEMA_VERSION,
    kind: 'fast',
    source: '',
    root_module: '',
    all_root_packages: [],
    excluded_packages: [],
    tested_root_packages: [],
    extra_modules: [...EXTRA_MODULES],
    duration_ms: 0,
    ok: false,
    error: null,
  }

  try {
    manifest.source = verifySourceCommit(options.source, repoRoot)

    const seenExcludes = new Set()
    for (const raw of options.excludes) {
      const pkg = normalizePkg(raw)
      if (seenExcludes.has(pkg)) throw new Error(`Duplicate --exclude package: ${pkg}`)
      seenExcludes.add(pkg)
    }
    manifest.excluded_packages = [...seenExcludes].sort()

    const modRes = spawnSync('go', ['list', '-m'], {
      cwd: repoRoot,
      env: goEnv,
      encoding: 'utf8',
      timeout: 60_000,
    })
    if (modRes.error || modRes.status !== 0) {
      throw new Error(`go list -m failed: ${modRes.stderr || modRes.error?.message || modRes.status}`)
    }
    const rootModule = String(modRes.stdout || '').trim()
    if (!rootModule) throw new Error('go list -m returned empty module path')
    manifest.root_module = rootModule

    const listRes = spawnSync('go', ['list', '-e', './...'], {
      cwd: repoRoot,
      env: goEnv,
      encoding: 'utf8',
      timeout: 120_000,
      maxBuffer: 16 * 1024 * 1024,
    })
    if (listRes.error || listRes.status !== 0) {
      throw new Error(`go list -e ./... failed: ${listRes.stderr || listRes.error?.message || listRes.status}`)
    }
    const allRootPackages = [
      ...new Set(
        String(listRes.stdout || '')
          .split(/\r?\n/)
          .map((line) => line.trim())
          .filter((pkg) => pkg && pkg !== rootModule),
      ),
    ].sort()
    if (allRootPackages.length === 0) throw new Error('go list -e ./... returned zero root packages')
    manifest.all_root_packages = allRootPackages

    const allRootSet = new Set(allRootPackages)
    const excludedFullSet = new Set()
    for (const relPkg of manifest.excluded_packages) {
      const fullPkg = `${rootModule}/${relPkg.slice(2)}`
      if (!allRootSet.has(fullPkg)) {
        throw new Error(`Excluded package ${relPkg} (${fullPkg}) was not found in root module packages`)
      }
      excludedFullSet.add(fullPkg)
    }

    const testedRootPackages = allRootPackages.filter((pkg) => !excludedFullSet.has(pkg))
    if (testedRootPackages.length === 0) {
      throw new Error('Excluding sharded packages left zero root packages to test')
    }
    manifest.tested_root_packages = testedRootPackages

    runCheckedCommand('go', ['test', '-trimpath', ...testedRootPackages], {
      cwd: repoRoot,
      env: goEnv,
    })
    for (const modDir of EXTRA_MODULES) {
      runCheckedCommand('go', ['test', '-trimpath', './...'], {
        cwd: join(repoRoot, modDir),
        env: goEnv,
      })
    }

    manifest.ok = true
    manifest.duration_ms = Date.now() - startedAt
    writeJsonFile(outputPath, manifest)
    process.stdout.write(
      `[backend-ci] fast OK: ${testedRootPackages.length} root packages + ${EXTRA_MODULES.length} extra modules in ${(manifest.duration_ms / 1000).toFixed(1)}s\n`,
    )
    return 0
  } catch (error) {
    manifest.error = error.message
    manifest.duration_ms = Date.now() - startedAt
    writeJsonFile(outputPath, manifest)
    process.stderr.write(`[backend-ci] fast FAILED: ${error.message}\n`)
    return 1
  }
}

async function runShard(options, repoRoot = DEFAULT_REPO_ROOT) {
  if (!options.outputDir) throw new Error('--output-dir is required for run-shard')
  const pkg = normalizePkg(options.pkg)
  const { index, total } = parseShardSpec(options.shard)
  const startedAt = Date.now()
  const goEnv = { ...process.env, GOWORK: 'off' }
  const outputPath = join(
    resolve(options.outputDir),
    `shard-${pkgSlug(pkg)}-${index}-of-${total}.json`,
  )
  const manifest = {
    schema_version: SCHEMA_VERSION,
    kind: 'shard',
    source: '',
    package: pkg,
    shard_index: index,
    shard_total: total,
    inventory: [],
    inventory_sha256: '',
    weights_sha256: '',
    partition_sha256: '',
    assigned: [],
    executed: {},
    counts: { assigned: 0, passed: 0, skipped: 0, failed: 0 },
    failed_tests: [],
    failed_events: 0,
    chunks: 0,
    exit_code: 1,
    duration_ms: 0,
    ok: false,
    error: null,
  }

  let collector = null
  let tailPrinted = false
  const printTailOnce = () => {
    if (tailPrinted || !collector) return
    tailPrinted = true
    const tail = collector.finalize().tailLines
    if (tail.length > 0) {
      process.stderr.write(`--- last ${tail.length} line(s) from ${pkg} shard ${index}/${total} ---\n`)
      process.stderr.write(tail.join(''))
      if (!tail[tail.length - 1].endsWith('\n')) process.stderr.write('\n')
    }
  }

  try {
    manifest.source = verifySourceCommit(options.source, repoRoot)
    const { config: weightsConfig, sha256: weightsSha } = loadWeights(options.weights)
    manifest.weights_sha256 = weightsSha

    const listRes = spawnSync('go', ['test', '-trimpath', '-list', '^(Test|Example|Fuzz)', pkg], {
      cwd: repoRoot,
      env: goEnv,
      encoding: 'utf8',
      timeout: 300_000,
      maxBuffer: 16 * 1024 * 1024,
    })
    if (listRes.error || listRes.status !== 0) {
      if (listRes.stdout) process.stderr.write(listRes.stdout)
      if (listRes.stderr) process.stderr.write(listRes.stderr)
      throw new Error(
        `go test -list failed for ${pkg}: ${listRes.error?.message || `exit code ${listRes.status}`}`,
      )
    }

    const inventory = parseTestList(listRes.stdout)
    manifest.inventory = inventory
    manifest.inventory_sha256 = sha256Json(inventory)

    const partition = partitionTests(
      inventory,
      total,
      weightsConfig.packages[pkg] || {},
      weightsConfig.default_weight_ms,
    )
    manifest.partition_sha256 = partition.partitionSha256

    const assigned = partition.assignments[index - 1]
    if (!assigned || assigned.length === 0) {
      throw new Error(`Shard ${index}/${total} for ${pkg} received zero assigned tests`)
    }
    manifest.assigned = assigned

    const chunks = chunkTestNames(assigned)
    manifest.chunks = chunks.length

    collector = createGoTestJsonCollector({
      onFailureOutput: (text) => process.stderr.write(text),
    })

    let combinedExitCode = 0
    for (const chunk of chunks) {
      const res = await runCommandStreaming(
        'go',
        ['test', '-trimpath', '-json', '-run', chunk.regex, pkg],
        {
          cwd: repoRoot,
          env: goEnv,
          onLine: (line) => collector.feedLine(line),
        },
      )
      if (res.spawnError) {
        combinedExitCode = 1
        throw new Error(`Failed to spawn go test for ${pkg}: ${res.spawnError.message}`)
      }
      if (res.signal) {
        combinedExitCode = 1
        throw new Error(`go test for ${pkg} terminated by signal ${res.signal}`)
      }
      if (res.exitCode !== 0 && combinedExitCode === 0) {
        combinedExitCode = res.exitCode ?? 1
      }
    }

    const result = collector.finalize()
    const sortedExecuted = {}
    let passed = 0
    let skipped = 0
    let failed = 0
    for (const name of [...result.executed.keys()].sort()) {
      const status = result.executed.get(name)
      sortedExecuted[name] = status
      if (status === 'pass') passed += 1
      else if (status === 'skip') skipped += 1
      else failed += 1
    }

    manifest.executed = sortedExecuted
    manifest.counts = { assigned: assigned.length, passed, skipped, failed }
    manifest.failed_tests = result.failedTests
    manifest.failed_events = result.failedEvents
    manifest.exit_code = combinedExitCode

    const assignedSet = new Set(assigned)
    const missing = assigned.filter((name) => !result.executed.has(name))
    const unexpected = Object.keys(sortedExecuted).filter((name) => !assignedSet.has(name))

    const problems = []
    if (combinedExitCode !== 0) problems.push(`go test exited with ${combinedExitCode}`)
    if (result.failedEvents > 0) problems.push(`${result.failedEvents} failure event(s): ${result.failedTests.join(', ')}`)
    if (result.parseErrors > 0) problems.push(`${result.parseErrors} malformed go test -json line(s)`)
    if (missing.length > 0) problems.push(`missing ${missing.length} assigned test(s): ${missing.slice(0, 5).join(', ')}`)
    if (unexpected.length > 0) problems.push(`unexpected ${unexpected.length} test(s): ${unexpected.slice(0, 5).join(', ')}`)

    if (problems.length > 0) {
      throw new Error(problems.join('; '))
    }

    manifest.ok = true
    manifest.duration_ms = Date.now() - startedAt
    writeJsonFile(outputPath, manifest)
    process.stdout.write(
      `[backend-ci] shard ${pkg} ${index}/${total} OK: ${assigned.length} assigned (${passed} passed, ${skipped} skipped, ${chunks.length} chunk(s)) in ${(manifest.duration_ms / 1000).toFixed(1)}s\n`,
    )
    return 0
  } catch (error) {
    manifest.error = error.message
    manifest.duration_ms = Date.now() - startedAt
    if (collector) {
      const result = collector.finalize()
      if (manifest.failed_tests.length === 0) manifest.failed_tests = result.failedTests
      if (manifest.failed_events === 0) manifest.failed_events = result.failedEvents
    }
    printTailOnce()
    writeJsonFile(outputPath, manifest)
    process.stderr.write(`[backend-ci] shard ${pkg} ${index}/${total} FAILED: ${error.message}\n`)
    return 1
  }
}

function collectJsonFiles(rootDir) {
  const files = []
  const walk = (dir) => {
    const entries = readdirSync(dir, { withFileTypes: true }).sort((a, b) =>
      a.name < b.name ? -1 : a.name > b.name ? 1 : 0,
    )
    for (const entry of entries) {
      const fullPath = join(dir, entry.name)
      if (entry.isDirectory()) {
        walk(fullPath)
        continue
      }
      if (!entry.isFile() || !entry.name.endsWith('.json')) continue
      if (dir === rootDir && entry.name === 'acceptance.json') continue
      files.push(fullPath)
    }
  }
  walk(rootDir)
  return files
}

function validateFastManifest(manifest, expectedPkgs) {
  if (manifest.ok !== true || manifest.error !== null) {
    throw new Error(`fast manifest did not succeed: ${manifest.error || 'ok != true'}`)
  }
  if (typeof manifest.root_module !== 'string' || !manifest.root_module.trim()) {
    throw new Error('fast manifest missing root_module')
  }
  if (!isSortedUniqueStrings(manifest.all_root_packages)) {
    throw new Error('fast manifest all_root_packages must be non-empty, sorted, and unique')
  }
  if (manifest.all_root_packages.includes(manifest.root_module)) {
    throw new Error('fast manifest all_root_packages must exclude root_module')
  }
  if (!isSortedUniqueStrings(manifest.excluded_packages)) {
    throw new Error('fast manifest excluded_packages must be non-empty, sorted, and unique')
  }
  if (!arraysEqual(manifest.excluded_packages, expectedPkgs)) {
    throw new Error(
      `fast manifest excluded_packages (${manifest.excluded_packages.join(', ')}) does not match expected shards (${expectedPkgs.join(', ')})`,
    )
  }
  if (!isSortedUniqueStrings(manifest.tested_root_packages)) {
    throw new Error('fast manifest tested_root_packages must be non-empty, sorted, and unique')
  }
  if (!arraysEqual(manifest.extra_modules, EXTRA_MODULES)) {
    throw new Error(
      `fast manifest extra_modules (${JSON.stringify(manifest.extra_modules)}) does not match required modules (${EXTRA_MODULES.join(', ')})`,
    )
  }

  const excludedFull = manifest.excluded_packages.map((pkg) => `${manifest.root_module}/${pkg.slice(2)}`)
  const seen = new Set()
  for (const pkg of manifest.tested_root_packages) {
    if (seen.has(pkg)) throw new Error(`fast manifest duplicate tested package: ${pkg}`)
    seen.add(pkg)
  }
  for (const pkg of excludedFull) {
    if (seen.has(pkg)) throw new Error(`fast manifest overlaps tested and excluded package: ${pkg}`)
    seen.add(pkg)
  }
  const union = [...seen].sort()
  if (!arraysEqual(union, manifest.all_root_packages)) {
    throw new Error('fast manifest tested + excluded packages do not equal all_root_packages')
  }
}

export function aggregateEvidence(
  { artifactsDir, source, expects, requireFast = false },
  deps = {},
) {
  if (!artifactsDir) throw new Error('--artifacts is required for aggregate')
  const resolvedDir = resolve(artifactsDir)
  if (!existsSync(resolvedDir)) {
    throw new Error(`Artifacts directory not found: ${resolvedDir}`)
  }

  const repoRoot = deps.repoRoot || DEFAULT_REPO_ROOT
  const expectedSource = deps.skipVerifySource
    ? String(source ?? '').trim().toLowerCase()
    : verifySourceCommit(source, repoRoot, deps.runSync)
  if (!FULL_SHA.test(expectedSource)) {
    throw new Error(`Expected a 40-character commit SHA, got ${JSON.stringify(source)}`)
  }

  if (!Array.isArray(expects) || expects.length === 0) {
    throw new Error('At least one --expect ./pkg:N specification is required for aggregate')
  }
  const expectedMap = new Map()
  for (const item of expects) {
    const parsed = typeof item === 'string' ? parseExpectSpec(item) : item
    const pkg = normalizePkg(parsed.pkg)
    const total = parsed.total
    if (!Number.isSafeInteger(total) || total < 2) {
      throw new Error(`Expected shard count must be >= 2 for ${pkg}`)
    }
    if (expectedMap.has(pkg)) {
      throw new Error(`Duplicate --expect entry for ${pkg}`)
    }
    expectedMap.set(pkg, total)
  }
  const expectedPkgsSorted = [...expectedMap.keys()].sort()

  const jsonFiles = collectJsonFiles(resolvedDir)
  if (jsonFiles.length === 0) {
    throw new Error(`No manifest JSON files found under ${resolvedDir}`)
  }

  const fastManifests = []
  const shardsByPkg = new Map()

  for (const filePath of jsonFiles) {
    const rel = relative(resolvedDir, filePath)
    let data
    try {
      data = JSON.parse(readFileSync(filePath, 'utf8'))
    } catch (error) {
      throw new Error(`Malformed manifest JSON ${rel}: ${error.message}`)
    }
    if (!data || typeof data !== 'object' || Array.isArray(data)) {
      throw new Error(`Manifest ${rel} must be a JSON object`)
    }
    if (data.schema_version !== SCHEMA_VERSION) {
      throw new Error(`Unsupported schema_version in ${rel}: ${data.schema_version}`)
    }
    if (String(data.source ?? '').toLowerCase() !== expectedSource) {
      throw new Error(`Manifest ${rel} source ${data.source} does not match expected ${expectedSource}`)
    }

    if (data.kind === 'fast') {
      fastManifests.push({ rel, data })
    } else if (data.kind === 'shard') {
      const pkg = normalizePkg(data.package)
      if (!expectedMap.has(pkg)) {
        throw new Error(`Unexpected shard manifest for unconfigured package ${pkg} in ${rel}`)
      }
      if (!shardsByPkg.has(pkg)) shardsByPkg.set(pkg, [])
      shardsByPkg.get(pkg).push({ rel, data })
    } else {
      throw new Error(`Unknown manifest kind in ${rel}: ${JSON.stringify(data.kind)}`)
    }
  }

  let fastSummary = null
  if (requireFast) {
    if (fastManifests.length !== 1) {
      throw new Error(`Expected exactly 1 fast manifest, found ${fastManifests.length}`)
    }
    validateFastManifest(fastManifests[0].data, expectedPkgsSorted)
    fastSummary = {
      tested_root_packages: fastManifests[0].data.tested_root_packages.length,
      excluded_packages: fastManifests[0].data.excluded_packages,
      extra_modules: fastManifests[0].data.extra_modules,
      duration_ms: fastManifests[0].data.duration_ms,
    }
  } else if (fastManifests.length > 0) {
    if (fastManifests.length > 1) {
      throw new Error(`Expected at most 1 fast manifest, found ${fastManifests.length}`)
    }
    validateFastManifest(fastManifests[0].data, expectedPkgsSorted)
    fastSummary = {
      tested_root_packages: fastManifests[0].data.tested_root_packages.length,
      excluded_packages: fastManifests[0].data.excluded_packages,
      extra_modules: fastManifests[0].data.extra_modules,
      duration_ms: fastManifests[0].data.duration_ms,
    }
  }

  const packageSummaries = {}
  const summaryRows = []

  if (fastSummary) {
    summaryRows.push({
      label: 'fast (remaining root + extra modules)',
      tests: `${fastSummary.tested_root_packages} pkgs + ${fastSummary.extra_modules.length} mods`,
      passed: 'ok',
      skipped: '-',
      durationSec: ((fastSummary.duration_ms || 0) / 1000).toFixed(1),
    })
  }

  for (const pkg of expectedPkgsSorted) {
    const expectedTotal = expectedMap.get(pkg)
    const shards = shardsByPkg.get(pkg) || []
    if (shards.length !== expectedTotal) {
      throw new Error(`Package ${pkg}: expected ${expectedTotal} shard manifests, found ${shards.length}`)
    }

    const byIndex = new Map()
    for (const entry of shards) {
      const { rel, data } = entry
      if (data.shard_total !== expectedTotal) {
        throw new Error(`Manifest ${rel}: shard_total ${data.shard_total} != expected ${expectedTotal}`)
      }
      if (!Number.isSafeInteger(data.shard_index) || data.shard_index < 1 || data.shard_index > expectedTotal) {
        throw new Error(`Manifest ${rel}: shard_index out of range: ${data.shard_index}`)
      }
      if (byIndex.has(data.shard_index)) {
        throw new Error(`Package ${pkg}: duplicate shard index ${data.shard_index} (${rel})`)
      }
      if (data.ok !== true || data.exit_code !== 0 || data.error !== null) {
        throw new Error(`Manifest ${rel} failed: ${data.error || `exit_code=${data.exit_code}`}`)
      }
      if (data.failed_events !== 0 || !Array.isArray(data.failed_tests) || data.failed_tests.length !== 0) {
        throw new Error(`Manifest ${rel} recorded failure events or failed tests`)
      }
      byIndex.set(data.shard_index, entry)
    }

    const ref = byIndex.get(1).data
    if (!isSortedUniqueStrings(ref.inventory)) {
      throw new Error(`Package ${pkg}: inventory must be non-empty, sorted, and unique`)
    }
    const refInventorySha = sha256Json(ref.inventory)
    if (ref.inventory_sha256 !== refInventorySha) {
      throw new Error(`Package ${pkg}: inventory_sha256 does not match inventory contents`)
    }
    if (!/^[0-9a-f]{64}$/.test(String(ref.weights_sha256 ?? ''))) {
      throw new Error(`Package ${pkg}: invalid weights_sha256`)
    }
    if (!/^[0-9a-f]{64}$/.test(String(ref.partition_sha256 ?? ''))) {
      throw new Error(`Package ${pkg}: invalid partition_sha256`)
    }

    const covered = new Set()
    let pkgPassed = 0
    let pkgSkipped = 0

    for (let idx = 1; idx <= expectedTotal; idx += 1) {
      const entry = byIndex.get(idx)
      if (!entry) throw new Error(`Package ${pkg}: missing shard ${idx}/${expectedTotal}`)
      const { rel, data } = entry
      if (!arraysEqual(data.inventory, ref.inventory)) {
        throw new Error(`Manifest ${rel}: inventory differs across shards for ${pkg}`)
      }
      if (data.inventory_sha256 !== ref.inventory_sha256) {
        throw new Error(`Manifest ${rel}: inventory_sha256 differs across shards for ${pkg}`)
      }
      if (data.weights_sha256 !== ref.weights_sha256) {
        throw new Error(`Manifest ${rel}: weights_sha256 differs across shards for ${pkg}`)
      }
      if (data.partition_sha256 !== ref.partition_sha256) {
        throw new Error(`Manifest ${rel}: partition_sha256 differs across shards for ${pkg}`)
      }
      if (!isSortedUniqueStrings(data.assigned)) {
        throw new Error(`Manifest ${rel}: assigned must be non-empty, sorted, and unique`)
      }
      if (!data.executed || typeof data.executed !== 'object' || Array.isArray(data.executed)) {
        throw new Error(`Manifest ${rel}: executed must be an object`)
      }
      const executedKeys = Object.keys(data.executed).sort()
      if (!arraysEqual(executedKeys, data.assigned)) {
        throw new Error(`Manifest ${rel}: executed tests do not exactly match assigned tests`)
      }

      let passed = 0
      let skipped = 0
      for (const name of data.assigned) {
        const status = data.executed[name]
        if (status === 'pass') passed += 1
        else if (status === 'skip') skipped += 1
        else throw new Error(`Manifest ${rel}: invalid executed status ${JSON.stringify(status)} for ${name}`)
        if (covered.has(name)) {
          throw new Error(`Package ${pkg}: duplicate test ${name} across shards`)
        }
        covered.add(name)
      }

      if (
        !data.counts ||
        data.counts.assigned !== data.assigned.length ||
        data.counts.passed !== passed ||
        data.counts.skipped !== skipped ||
        data.counts.failed !== 0
      ) {
        throw new Error(`Manifest ${rel}: counts disagree with executed results`)
      }

      pkgPassed += passed
      pkgSkipped += skipped
      summaryRows.push({
        label: `${pkg} shard ${idx}/${expectedTotal}`,
        tests: String(data.assigned.length),
        passed: String(passed),
        skipped: String(skipped),
        durationSec: ((data.duration_ms || 0) / 1000).toFixed(1),
      })
    }

    const coveredSorted = [...covered].sort()
    if (!arraysEqual(coveredSorted, ref.inventory)) {
      throw new Error(`Package ${pkg}: union of shards does not equal complete inventory`)
    }

    packageSummaries[pkg] = {
      shards: expectedTotal,
      tests: ref.inventory.length,
      passed: pkgPassed,
      skipped: pkgSkipped,
      inventory_sha256: ref.inventory_sha256,
      partition_sha256: ref.partition_sha256,
    }
  }

  const acceptance = {
    schema_version: SCHEMA_VERSION,
    ok: true,
    source: expectedSource,
    fast: fastSummary,
    packages: packageSummaries,
  }

  const mdLines = [
    '### Backend CI Aggregate Summary',
    '',
    `Source: \`${expectedSource}\``,
    '',
    '| Job / Shard | Tests | Passed | Skipped | Duration (s) |',
    '| --- | ---: | ---: | ---: | ---: |',
  ]
  for (const row of summaryRows) {
    mdLines.push(`| ${row.label} | ${row.tests} | ${row.passed} | ${row.skipped} | ${row.durationSec} |`)
  }
  const summaryMd = `${mdLines.join('\n')}\n`

  writeJsonFile(join(resolvedDir, 'acceptance.json'), acceptance)
  writeFileSync(join(resolvedDir, 'summary.md'), summaryMd, 'utf8')
  return { acceptance, summaryMd }
}

export async function main(argv = process.argv.slice(2)) {
  let parsed
  try {
    parsed = parseSubcommandArgs(argv)
  } catch (error) {
    process.stderr.write(`[backend-ci] ${error.message}\n`)
    return 2
  }
  const { subcommand, options } = parsed
  if (subcommand === 'run-fast') {
    return runFast(options)
  }
  if (subcommand === 'run-shard') {
    return runShard(options)
  }
  if (subcommand === 'aggregate') {
    try {
      const { acceptance } = aggregateEvidence({
        artifactsDir: options.artifacts,
        source: options.source,
        expects: options.expects,
        requireFast: options.requireFast,
      })
      const pkgParts = Object.entries(acceptance.packages).map(
        ([pkg, info]) => `${pkg}=${info.tests} (${info.shards} shards)`,
      )
      process.stdout.write(`[backend-ci] aggregate OK: ${pkgParts.join(', ')}\n`)
      return 0
    } catch (error) {
      process.stderr.write(`[backend-ci] aggregate FAILED: ${error.message}\n`)
      return 1
    }
  }
  process.stderr.write(`[backend-ci] Unknown subcommand: ${subcommand}\n`)
  return 2
}

if (
  process.argv[1] &&
  existsSync(process.argv[1]) &&
  realpathSync(process.argv[1]) === realpathSync(fileURLToPath(import.meta.url))
) {
  process.exitCode = await main()
}
