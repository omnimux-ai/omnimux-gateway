#!/usr/bin/env node
/**
 * scripts/ops/check-go-layer-deps.mjs
 *
 * Enforces a lightweight downward-only dependency ratchet on the root Go module:
 * lower-layer directories (model, common, pkg, constant, dto, types) may not add
 * new imports of upper-layer directories (service, relay, controller, router,
 * middleware) beyond the frozen baseline in scripts/ops/go-layer-deps-baseline.json.
 *
 * Standalone Go modules (`relaykit/`, `tokenkit/`, `services/`) are already
 * isolated by separate `GOWORK=off` builds and are excluded here.
 *
 * Usage:
 *   node scripts/ops/check-go-layer-deps.mjs [--root <dir>] [--baseline <file>] [--strict-prune]
 */

import { existsSync, readdirSync, readFileSync, realpathSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { scanFileLines } from './check-test-hygiene.mjs'

const DEFAULT_ROOT = resolve(fileURLToPath(new URL('../..', import.meta.url)))
const DEFAULT_BASELINE_REL = 'scripts/ops/go-layer-deps-baseline.json'
const ALLOWED_ORIGINS = new Set(['upstream-legacy', 'fork-debt', 'upstream-sync'])
const EXCLUDED_TOP_DIRS = new Set([
  '.git',
  '.worktrees',
  'node_modules',
  'web',
  'cli',
  'docs',
  'electron',
  'relaykit',
  'tokenkit',
  'services',
])

export function readRootModulePath(repoRoot) {
  const goModPath = join(repoRoot, 'go.mod')
  const content = readFileSync(goModPath, 'utf8')
  const match = content.match(/^module\s+(\S+)/m)
  if (!match) {
    throw new Error(`Could not determine module path from ${goModPath}`)
  }
  return match[1]
}

export function parseGoImports(sourceText) {
  const noComments = scanFileLines('sample.go', sourceText)
    .map((entry) => (entry.inMultilineString ? '' : entry.code))
    .join('\n')
  const imports = new Set()

  // Grouped import blocks: `import ( ... )`
  for (const block of noComments.matchAll(/(?:^|[\n;])[ \t]*import\s*\(([\s\S]*?)\)/g)) {
    for (const spec of block[1].matchAll(/(?:^|[\n;])[ \t]*(?:[A-Za-z_][A-Za-z0-9_]*|\.|_)?[ \t]*(?:"([^"]+)"|`([^`]+)`)/g)) {
      const pkg = spec[1] || spec[2]
      if (pkg) imports.add(pkg)
    }
  }

  // Single-line imports: `import [alias] "pkg"` (including semicolon-separated statements)
  for (const single of noComments.matchAll(/(?:^|[\n;])[ \t]*import[ \t]+(?:[A-Za-z_][A-Za-z0-9_]*|\.|_)?[ \t]*(?:"([^"]+)"|`([^`]+)`)/g)) {
    const pkg = single[1] || single[2]
    if (pkg) imports.add(pkg)
  }

  return [...imports].sort()
}

export function loadBaseline(baselinePath) {
  let raw
  try {
    raw = JSON.parse(readFileSync(baselinePath, 'utf8'))
  } catch (err) {
    throw new Error(`Failed to read/parse baseline ${baselinePath}: ${err.message}`)
  }
  if (!raw || typeof raw !== 'object' || raw.version !== 1) {
    throw new Error(`Baseline ${baselinePath} must be a JSON object with version: 1`)
  }
  if (!Array.isArray(raw.lowerLayers) || raw.lowerLayers.length === 0 || !raw.lowerLayers.every((x) => typeof x === 'string' && x.trim())) {
    throw new Error(`Baseline ${baselinePath} field "lowerLayers" must be a non-empty string array`)
  }
  if (!Array.isArray(raw.upperLayers) || raw.upperLayers.length === 0 || !raw.upperLayers.every((x) => typeof x === 'string' && x.trim())) {
    throw new Error(`Baseline ${baselinePath} field "upperLayers" must be a non-empty string array`)
  }
  if (!Array.isArray(raw.entries)) {
    throw new Error(`Baseline ${baselinePath} field "entries" must be an array`)
  }

  const seen = new Set()
  const entries = []
  for (const entry of raw.entries) {
    if (!entry || typeof entry !== 'object') {
      throw new Error(`Baseline ${baselinePath} contains a non-object entry`)
    }
    const source = typeof entry.source === 'string' ? entry.source.trim() : ''
    const target = typeof entry.target === 'string' ? entry.target.trim() : ''
    const origin = typeof entry.origin === 'string' ? entry.origin.trim() : ''
    if (!source || !target) {
      throw new Error(`Baseline ${baselinePath} entry must have non-empty string source and target`)
    }
    if (!ALLOWED_ORIGINS.has(origin)) {
      throw new Error(`Baseline ${baselinePath} entry ${source} -> ${target} has invalid origin: ${origin}`)
    }
    const key = `${source} -> ${target}`
    if (seen.has(key)) {
      throw new Error(`Baseline ${baselinePath} contains duplicate entry: ${key}`)
    }
    seen.add(key)
    entries.push({ source, target, origin })
  }

  return {
    lowerLayers: new Set(raw.lowerLayers),
    upperLayers: new Set(raw.upperLayers),
    entries,
  }
}

function collectGoFiles(dir, relPrefix, out) {
  for (const dirent of readdirSync(dir, { withFileTypes: true })) {
    const name = dirent.name
    if (relPrefix === '' && EXCLUDED_TOP_DIRS.has(name)) continue
    const absPath = join(dir, name)
    const relPath = relPrefix ? `${relPrefix}/${name}` : name
    if (dirent.isDirectory()) {
      if (name === '.git' || name === '.worktrees' || name === 'node_modules') continue
      collectGoFiles(absPath, relPath, out)
    } else if (dirent.isFile() && name.endsWith('.go') && !name.endsWith('_test.go')) {
      out.push({ absPath, relPath })
    }
  }
}

export function scanGoLayerDeps({ repoRoot, modulePath, lowerLayers, upperLayers }) {
  const files = []
  collectGoFiles(repoRoot, '', files)
  const prefix = `${modulePath}/`
  const edges = []

  for (const { absPath, relPath } of files) {
    const slashIdx = relPath.indexOf('/')
    if (slashIdx === -1) continue
    const srcLayer = relPath.slice(0, slashIdx)
    if (!lowerLayers.has(srcLayer)) continue
    const text = readFileSync(absPath, 'utf8')
    for (const imp of parseGoImports(text)) {
      if (!imp.startsWith(prefix)) continue
      const target = imp.slice(prefix.length)
      const dstLayer = target.split('/')[0]
      if (upperLayers.has(dstLayer)) {
        edges.push({ source: relPath, target })
      }
    }
  }

  return edges.sort((a, b) => `${a.source} -> ${a.target}`.localeCompare(`${b.source} -> ${b.target}`))
}

export function checkGoLayerDeps({ repoRoot = DEFAULT_ROOT, baselinePath = join(repoRoot, DEFAULT_BASELINE_REL), strictPrune = false } = {}) {
  const modulePath = readRootModulePath(repoRoot)
  const baseline = loadBaseline(baselinePath)
  const discovered = scanGoLayerDeps({
    repoRoot,
    modulePath,
    lowerLayers: baseline.lowerLayers,
    upperLayers: baseline.upperLayers,
  })

  const baselineKeys = new Set(baseline.entries.map((e) => `${e.source} -> ${e.target}`))
  const discoveredKeys = new Set(discovered.map((e) => `${e.source} -> ${e.target}`))

  const addedViolations = discovered.filter((e) => !baselineKeys.has(`${e.source} -> ${e.target}`))
  const staleEntries = baseline.entries.filter((e) => !discoveredKeys.has(`${e.source} -> ${e.target}`))

  return {
    modulePath,
    discovered,
    addedViolations,
    staleEntries,
    ok: addedViolations.length === 0 && (!strictPrune || staleEntries.length === 0),
  }
}

function parseArgs(argv) {
  const opts = { root: DEFAULT_ROOT, baseline: '', strictPrune: false }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--strict-prune') opts.strictPrune = true
    else if (arg === '--root') {
      if (argv[i + 1] === undefined) throw new Error('missing value for --root')
      opts.root = resolve(argv[i + 1])
      i += 1
    } else if (arg === '--baseline') {
      if (argv[i + 1] === undefined) throw new Error('missing value for --baseline')
      opts.baseline = resolve(argv[i + 1])
      i += 1
    } else {
      throw new Error(`unknown argument: ${arg}`)
    }
  }
  return opts
}

export function main(argv = process.argv.slice(2), { stdout = process.stdout, stderr = process.stderr } = {}) {
  let opts
  try {
    opts = parseArgs(argv)
  } catch (err) {
    stderr.write(`[go-layer-deps] ${err.message}\n`)
    return 2
  }
  let res
  try {
    res = checkGoLayerDeps({
      repoRoot: opts.root,
      baselinePath: opts.baseline || join(opts.root, DEFAULT_BASELINE_REL),
      strictPrune: opts.strictPrune,
    })
  } catch (err) {
    stderr.write(`[go-layer-deps] ${err.message}\n`)
    return 1
  }

  for (const v of res.addedViolations) {
    stderr.write(
      `[go-layer-deps] FAIL ${v.source} -> ${v.target}\n  Fix: Move shared constants/types to types/, common/, or model/ instead of importing upper layer ${v.target}.\n`,
    )
  }
  if (res.staleEntries.length > 0) {
    const writer = opts.strictPrune ? stderr : stdout
    const level = opts.strictPrune ? 'FAIL' : 'NOTE'
    const baselineDisplay = opts.baseline || DEFAULT_BASELINE_REL
    for (const s of res.staleEntries) {
      writer.write(
        `[go-layer-deps] ${level} stale baseline entry: ${s.source} -> ${s.target} (no longer imported; prune it from ${baselineDisplay})\n`,
      )
    }
  }
  if (!res.ok) return 1
  stdout.write(`[go-layer-deps] PASS (${res.discovered.length} frozen reverse edge(s), 0 new)\n`)
  return 0
}

if (
  process.argv[1] &&
  existsSync(process.argv[1]) &&
  realpathSync(process.argv[1]) === realpathSync(fileURLToPath(import.meta.url))
) {
  process.exitCode = main()
}
