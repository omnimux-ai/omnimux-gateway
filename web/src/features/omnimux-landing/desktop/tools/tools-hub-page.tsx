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
import { Link, useNavigate } from '@tanstack/react-router'
import { useCallback, useEffect, useState } from 'react'

import { syncChatwootLocale } from '@/lib/chatwoot'

import '../assets/cn/fonts/smiley/result.css'
import '../desktop-cn.css'
import './tools.css'
import { DownloadProvider } from '../components/cn/download'
import { CnFooter } from '../components/cn/footer'
import { Icon, IconSprite } from '../components/cn/icons'
import { CnNav } from '../components/cn/nav'
import { LandingLangProvider, landingLangOption, useLanding } from '../i18n'
import type { LandingLang } from '../i18n/types'
import { TOOLS_HUB_PAGES, type HubCategory } from './catalog-content'
import { TOOLS_HUB_PATHS } from './catalog-paths'
import { TOOL_LOCALES, type ToolLocale } from './paths'

export interface ToolsHubPageProps {
  locale: ToolLocale
}

/** Public `/tools` index page rendered across six pinned URL locales. */
export function ToolsHubPage(props: ToolsHubPageProps) {
  const navigate = useNavigate()
  const langHref = useCallback((next: LandingLang) => TOOLS_HUB_PATHS[next], [])
  const onLangChange = useCallback(
    (next: LandingLang) => {
      void navigate({ href: langHref(next) })
    },
    [langHref, navigate]
  )

  return (
    <LandingLangProvider
      lang={props.locale}
      onLangChange={onLangChange}
      langs={TOOL_LOCALES}
      langHref={langHref}
    >
      <ToolsHubView locale={props.locale} />
    </LandingLangProvider>
  )
}

function ToolsHubView(props: ToolsHubPageProps) {
  const { lang, copy } = useLanding()
  const page = TOOLS_HUB_PAGES[props.locale]
  const [category, setCategory] = useState<HubCategory>('all')
  const [query, setQuery] = useState('')

  useEffect(() => {
    const root = document.documentElement
    const previousBg = root.style.backgroundColor
    const previousLang = root.lang
    root.style.backgroundColor = '#0C0B11'
    root.lang = landingLangOption(lang).htmlLang
    syncChatwootLocale(lang)
    return () => {
      root.style.backgroundColor = previousBg
      root.lang = previousLang
      syncChatwootLocale(previousLang)
    }
  }, [lang])

  const normalizedQuery = query.trim().toLowerCase()
  const visibleTools = page.tools.filter((item) => {
    const catOk = category === 'all' || item.category === category
    const queryOk =
      !normalizedQuery ||
      item.title.toLowerCase().includes(normalizedQuery) ||
      item.description.toLowerCase().includes(normalizedQuery) ||
      item.routeLabel.toLowerCase().includes(normalizedQuery)
    return catOk && queryOk
  })

  return (
    <div className='omc js'>
      <DownloadProvider page='tool'>
        <IconSprite />
        <a className='skip' href='#cn-main'>
          {copy.skip}
        </a>
        <CnNav anchorBase='/' current='tools' />
        <main id='cn-main'>
          <section className='tool tool-hub-hero'>
            <div className='hero-glow' aria-hidden='true' />
            <div className='wrap'>
              <nav className='tool-crumb' aria-label={copy.toolPage.crumbAria}>
                <Link to='/'>OmniMux</Link>
                <span aria-hidden='true'>/</span>
                <span aria-current='page'>{page.h1}</span>
              </nav>
              <h1 className='h1'>{page.h1}</h1>
              <p className='tool-sub'>{page.subtitle}</p>
            </div>
          </section>

          <section className='tool-sec tool-hub-sec'>
            <div className='wrap'>
              <div className='tool-hub-bar'>
                <div
                  className='tool-hub-tabs'
                  role='tablist'
                  aria-label={page.h1}
                >
                  {page.categories.map((cat) => (
                    <button
                      key={cat.key}
                      type='button'
                      role='tab'
                      className='tool-hub-tab'
                      aria-selected={category === cat.key}
                      onClick={() => setCategory(cat.key)}
                    >
                      {cat.label}
                    </button>
                  ))}
                </div>
                <div className='tool-hub-search'>
                  <label className='sr-only' htmlFor='tools-hub-search'>
                    {page.searchLabel}
                  </label>
                  <input
                    id='tools-hub-search'
                    type='search'
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    placeholder={page.searchPlaceholder}
                  />
                </div>
              </div>

              {visibleTools.length === 0 ? (
                <div className='tool-hub-empty'>{page.emptyLabel}</div>
              ) : (
                <div className='tool-hub-grid'>
                  {visibleTools.map((item) => (
                    <Link
                      key={item.id}
                      to={item.href}
                      className='tool-hub-card'
                    >
                      <div>
                        <div className='tool-hub-card-head'>
                          <span className='tool-hub-icon' aria-hidden='true'>
                            <Icon name={item.icon} />
                          </span>
                        </div>
                        <h2 className='tool-hub-title'>{item.title}</h2>
                        <p className='tool-hub-desc'>{item.description}</p>
                      </div>
                      <div className='tool-hub-route'>{item.routeLabel}</div>
                    </Link>
                  ))}
                </div>
              )}

              <div className='tool-hub-studio'>
                <div>
                  <h2 className='h2'>{page.studioTitle}</h2>
                  <p>{page.studioBody}</p>
                </div>
                <Link className='btn btn-primary' to='/ai-influencer-studio'>
                  {page.studioCta}
                </Link>
              </div>
            </div>
          </section>
        </main>
        <CnFooter anchorBase='/' />
      </DownloadProvider>
    </div>
  )
}
