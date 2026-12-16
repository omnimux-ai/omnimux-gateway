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
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  CLI_GITHUB_URL,
  DESKTOP_GITHUB_URL,
  DISCORD_URL,
  X_URL,
} from '../../lib/landing-urls.ts'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const headerFilePath = path.resolve(__dirname, '../landing-header.tsx')
const footerFilePath = path.resolve(__dirname, '../landing-footer.tsx')
const headerSource = readFileSync(headerFilePath, 'utf-8')
const footerSource = readFileSync(footerFilePath, 'utf-8')

describe('LandingHeader Social & GitHub Navigation Contracts', () => {
  test('constants have valid endpoints matching specifications', () => {
    assert.equal(
      DESKTOP_GITHUB_URL,
      'https://github.com/omnimux-ai/omnimux-client'
    )
    assert.equal(DISCORD_URL, 'https://discord.gg/uNPBDz3WNC')
    assert.equal(X_URL, 'https://x.com/OmniMuxai')
    assert.equal(
      CLI_GITHUB_URL,
      'https://github.com/omnimux-ai/omnimux-gateway'
    )
  })

  test('desktop header keeps only the two anchor destinations and folds away social links', () => {
    assert.ok(
      headerSource.includes("href: '#pricing'"),
      'header navLinks must include #pricing anchor'
    )
    assert.ok(
      headerSource.includes("href: '#works'"),
      'header navLinks must include #works anchor'
    )

    const desktopNavStart = headerSource.indexOf(
      'hidden items-center gap-2 lg:flex'
    )
    assert.ok(desktopNavStart !== -1, 'desktop action container must exist')
    const mobilePanelStart = headerSource.indexOf('mobileOpen && (')
    assert.ok(mobilePanelStart !== -1, 'Mobile menu panel must exist')

    const desktopNavSection = headerSource.slice(
      desktopNavStart,
      mobilePanelStart
    )
    assert.doesNotMatch(
      desktopNavSection,
      /\b(?:X_URL|DISCORD_URL|DESKTOP_GITHUB_URL|CLI_GITHUB_URL)\b/,
      'desktop header must fold away social and GitHub links'
    )
  })

  test('public surfaces render no language control, so visitors follow their system language', () => {
    assert.ok(
      !headerSource.includes('LanguageSwitcher'),
      'landing header must not render a language control'
    )

    const publicHeaderSource = readFileSync(
      path.resolve(
        __dirname,
        '../../../../components/layout/components/public-header.tsx'
      ),
      'utf-8'
    )
    assert.ok(
      !publicHeaderSource.includes('LanguageSwitcher'),
      'public header must not render a language control'
    )
  })

  test('header keeps accessible navigation labels and external _blank links enforce noopener noreferrer', () => {
    assert.match(
      headerSource,
      /aria-label=['"]OmniMux['"]/,
      'brand link must keep accessible OmniMux label'
    )
    assert.ok(
      headerSource.includes('Toggle navigation menu'),
      'mobile toggle button must keep accessible label'
    )
    assert.ok(
      headerSource.includes('aria-expanded={mobileOpen}'),
      'mobile toggle button must expose aria-expanded state'
    )

    const headerBlankMatches = (
      headerSource.match(/target=['"]_blank['"]/g) || []
    ).length
    const headerRelMatches = (
      headerSource.match(/rel=['"]noopener noreferrer['"]/g) || []
    ).length
    assert.equal(
      headerBlankMatches,
      headerRelMatches,
      'every target="_blank" in header must pair with rel="noopener noreferrer"'
    )

    const footerBlankMatches = (
      footerSource.match(/target=['"]_blank['"]/g) || []
    ).length
    const footerRelMatches = (
      footerSource.match(/rel=['"]noopener noreferrer['"]/g) || []
    ).length
    assert.ok(
      footerBlankMatches >= 1,
      'footer attribution must carry an external target="_blank" link'
    )
    assert.equal(
      footerBlankMatches,
      footerRelMatches,
      'every target="_blank" in footer must pair with rel="noopener noreferrer"'
    )
  })

  test('mobile navigation menu mirrors the folded header without social links', () => {
    const mobilePanelStart = headerSource.indexOf('mobileOpen && (')
    assert.ok(mobilePanelStart !== -1, 'Mobile menu panel must exist')

    const mobileSection = headerSource.slice(mobilePanelStart)
    assert.ok(
      mobileSection.includes('navLinks.map('),
      'mobile menu must render shared navLinks anchors'
    )
    assert.ok(
      mobileSection.includes('setMobileOpen(false)'),
      'mobile menu links must close the panel on click'
    )
    assert.doesNotMatch(
      mobileSection,
      /\b(?:X_URL|DISCORD_URL|DESKTOP_GITHUB_URL|CLI_GITHUB_URL)\b/,
      'mobile header must mirror folded layout without social or GitHub links'
    )
  })
})
