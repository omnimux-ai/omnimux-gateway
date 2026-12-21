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
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import zlib from 'node:zlib'

import { describe, expect, it } from 'vitest'

import {
  LOCALE_SPECS,
  writeSplitI18nArtifacts,
} from './split-i18n-public-keys.mjs'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const WEB_ROOT = path.resolve(__dirname, '..')

describe('split-i18n-public-keys', () => {
  it('partitions every locale into disjoint public/console bundles whose union is lossless', () => {
    const outDir = fs.mkdtempSync(path.join(os.tmpdir(), 'omnimux-i18n-split-'))
    try {
      const result = writeSplitI18nArtifacts({ webRoot: WEB_ROOT, outDir })
      expect(result.publicKeyCount).toBeGreaterThan(500)
      expect(result.publicKeyCount).toBeLessThan(result.totalKeys)

      for (const { code, file } of LOCALE_SPECS) {
        const full = JSON.parse(
          fs.readFileSync(path.join(WEB_ROOT, 'src/i18n/locales', file), 'utf8')
        ).translation
        const pub = JSON.parse(
          fs.readFileSync(path.join(outDir, `${code}.public.json`), 'utf8')
        ).translation
        const con = JSON.parse(
          fs.readFileSync(path.join(outDir, `${code}.console.json`), 'utf8')
        ).translation

        const pubKeys = Object.keys(pub)
        const conKeys = Object.keys(con)
        for (const key of pubKeys) {
          expect(Object.hasOwn(con, key)).toBe(false)
        }
        expect(pubKeys.length + conKeys.length).toBe(Object.keys(full).length)
        expect({ ...pub, ...con }).toEqual(full)
      }

      const enPub = JSON.parse(
        fs.readFileSync(path.join(outDir, 'en.public.json'), 'utf8')
      ).translation
      const enCon = JSON.parse(
        fs.readFileSync(path.join(outDir, 'en.console.json'), 'utf8')
      ).translation
      for (const key of [
        'Sign in',
        'Download for macOS',
        'Download for Windows',
        'Pricing',
      ]) {
        expect(Object.hasOwn(enPub, key)).toBe(true)
      }
      for (const key of [
        'Channel Affinity',
        'High-risk status code retry confirmation text',
      ]) {
        expect(Object.hasOwn(enCon, key)).toBe(true)
        expect(Object.hasOwn(enPub, key)).toBe(false)
      }

      const zhPubBytes = fs.readFileSync(path.join(outDir, 'zhCN.public.json'))
      const zhPubGzipBytes = zlib.gzipSync(zhPubBytes).length
      expect(zhPubGzipBytes).toBeLessThan(60 * 1024)
      expect(fs.existsSync(path.join(outDir, 'split-loaders.ts'))).toBe(true)
    } finally {
      fs.rmSync(outDir, { recursive: true, force: true })
    }
  })
})
