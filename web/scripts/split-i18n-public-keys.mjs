/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

import { parse } from '@babel/parser'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const WEB_ROOT = path.resolve(__dirname, '..')
const DEFAULT_OUT_DIR = path.join(WEB_ROOT, 'node_modules/.cache/omnimux-i18n')

export const LOCALE_SPECS = [
  { code: 'en', file: 'en.json' },
  { code: 'zhCN', file: 'zh.json' },
  { code: 'fr', file: 'fr.json' },
  { code: 'ru', file: 'ru.json' },
  { code: 'ja', file: 'ja.json' },
  { code: 'vi', file: 'vi.json' },
  { code: 'zhTW', file: 'zh-TW.json' },
]

const PUBLIC_SCAN_ROOTS = [
  'src/components',
  'src/context',
  'src/hooks',
  'src/lib',
  'src/stores',
  'src/utils',
  'src/routes',
  'src/features/about',
  'src/features/auth',
  'src/features/errors',
  'src/features/guides',
  'src/features/inspiration-community',
  'src/features/legal',
  'src/features/legal-pages',
  'src/features/omnimux-landing',
  'src/features/pricing',
  'src/features/rankings',
  'src/features/site-metadata',
]

const EXCLUDED_DIRS = new Set([
  'src/routes/_authenticated',
  'src/routes/influencer',
  'src/routes/setup',
])

const EXCLUDED_FILES = new Set(['src/i18n/static-keys.ts'])

function walkSourceFiles(absDir, webRoot, out) {
  if (!fs.existsSync(absDir)) return
  for (const entry of fs.readdirSync(absDir, { withFileTypes: true })) {
    const absPath = path.join(absDir, entry.name)
    const relPath = path.relative(webRoot, absPath).replaceAll(path.sep, '/')
    if (entry.isDirectory()) {
      if (
        entry.name === 'node_modules' ||
        entry.name === 'locales' ||
        entry.name === '__tests__' ||
        EXCLUDED_DIRS.has(relPath)
      ) {
        continue
      }
      walkSourceFiles(absPath, webRoot, out)
      continue
    }
    if (EXCLUDED_FILES.has(relPath)) continue
    if (!/\.[jt]sx?$/.test(entry.name)) continue
    if (/\.(test|spec)\.[jt]sx?$/.test(entry.name)) continue
    out.push(absPath)
  }
}

function collectStringLiterals(node, knownKeys, out) {
  if (!node || typeof node !== 'object') return
  if (node.type === 'StringLiteral' && knownKeys.has(node.value)) {
    out.add(node.value)
  } else if (
    node.type === 'TemplateLiteral' &&
    node.expressions.length === 0 &&
    node.quasis.length === 1
  ) {
    const cooked = node.quasis[0]?.value?.cooked
    if (typeof cooked === 'string' && knownKeys.has(cooked)) {
      out.add(cooked)
    }
  }
  for (const [key, value] of Object.entries(node)) {
    if (key === 'loc' || key === 'comments' || key === 'tokens') continue
    if (Array.isArray(value)) {
      for (const item of value) collectStringLiterals(item, knownKeys, out)
    } else if (value && typeof value === 'object') {
      collectStringLiterals(value, knownKeys, out)
    }
  }
}

export function collectPublicI18nKeys(webRoot = WEB_ROOT) {
  const enData = JSON.parse(
    fs.readFileSync(path.join(webRoot, 'src/i18n/locales/en.json'), 'utf8')
  )
  const knownKeys = new Set(Object.keys(enData.translation ?? {}))
  const files = []
  for (const relRoot of PUBLIC_SCAN_ROOTS) {
    walkSourceFiles(path.join(webRoot, relRoot), webRoot, files)
  }
  const publicKeys = new Set()
  for (const filePath of files) {
    const source = fs.readFileSync(filePath, 'utf8')
    const ast = parse(source, {
      sourceType: 'unambiguous',
      plugins: ['jsx', 'typescript'],
    })
    collectStringLiterals(ast.program, knownKeys, publicKeys)
  }
  return { publicKeys, scannedFiles: files.length, totalKeys: knownKeys.size }
}

export function partitionLocaleTable(translation, publicKeys) {
  const publicEntries = {}
  const consoleEntries = {}
  for (const [key, value] of Object.entries(translation)) {
    if (publicKeys.has(key)) {
      publicEntries[key] = value
    } else {
      consoleEntries[key] = value
    }
  }
  return { publicEntries, consoleEntries }
}

function buildSplitLoadersSource() {
  const publicLines = LOCALE_SPECS.map(
    ({ code }) =>
      `  ${code}: () => import('./${code}.public.json').then((mod) => namespaceOf(mod.default)),`
  )
  const consoleLines = LOCALE_SPECS.map(
    ({ code }) =>
      `  ${code}: () => import('./${code}.console.json').then((mod) => namespaceOf(mod.default)),`
  )
  return `/* Generated by scripts/split-i18n-public-keys.mjs — do not edit. */
import type { InterfaceLanguageCode } from '@/i18n/languages'

type TranslationNamespace = Record<string, unknown>
type LocaleFile = { translation: TranslationNamespace }

const namespaceOf = (file: LocaleFile): TranslationNamespace => file.translation

export const publicLocaleLoaders: Record<
  InterfaceLanguageCode,
  () => Promise<TranslationNamespace>
> = {
${publicLines.join('\n')}
}

export const consoleLocaleLoaders: Record<
  InterfaceLanguageCode,
  () => Promise<TranslationNamespace>
> = {
${consoleLines.join('\n')}
}
`
}

export function writeSplitI18nArtifacts({
  webRoot = WEB_ROOT,
  outDir = DEFAULT_OUT_DIR,
} = {}) {
  const { publicKeys, scannedFiles, totalKeys } = collectPublicI18nKeys(webRoot)
  fs.mkdirSync(outDir, { recursive: true })
  const stats = {}
  for (const { code, file } of LOCALE_SPECS) {
    const raw = JSON.parse(
      fs.readFileSync(path.join(webRoot, 'src/i18n/locales', file), 'utf8')
    )
    const { publicEntries, consoleEntries } = partitionLocaleTable(
      raw.translation ?? {},
      publicKeys
    )
    fs.writeFileSync(
      path.join(outDir, `${code}.public.json`),
      JSON.stringify({ translation: publicEntries })
    )
    fs.writeFileSync(
      path.join(outDir, `${code}.console.json`),
      JSON.stringify({ translation: consoleEntries })
    )
    stats[code] = {
      publicKeys: Object.keys(publicEntries).length,
      consoleKeys: Object.keys(consoleEntries).length,
    }
  }
  fs.writeFileSync(
    path.join(outDir, 'split-loaders.ts'),
    buildSplitLoadersSource()
  )
  return {
    outDir,
    scannedFiles,
    totalKeys,
    publicKeyCount: publicKeys.size,
    stats,
  }
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  const result = writeSplitI18nArtifacts()
  console.log(JSON.stringify(result, null, 2))
}
