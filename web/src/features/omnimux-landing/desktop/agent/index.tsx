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

import '../assets/cn/fonts/smiley/result.css'
import '../desktop-cn.css'
import './agent.css'
import { syncChatwootLocale } from '@/lib/chatwoot'

import { AgentBrandIcon } from '../components/cn/agent-brand-icon'
import { DownloadProvider } from '../components/cn/download'
import { CnFooter } from '../components/cn/footer'
import { Icon, IconSprite } from '../components/cn/icons'
import { CnNav } from '../components/cn/nav'
import { LandingLangProvider, landingLangOption, useLanding } from '../i18n'
import type { LandingLang } from '../i18n/types'
import { AgentCards, AgentKindTabs } from './components/agent-cards'
import { AgentDiagnostics } from './components/agent-diagnostics'
import { AgentInstall } from './components/agent-install'
import { AgentMcpPanel } from './components/agent-mcp-panel'
import { AgentSkillCatalog } from './components/agent-skill-catalog'
import { AgentTry } from './components/agent-try'
import {
  AGENT_FLOW_HOSTS,
  AGENT_PATHS,
  type AgentHostId,
  type AgentKind,
  type AgentLocale,
} from './content'
import { AGENT_PAGES } from './locales'

export type AgentPageProps = {
  kind: AgentKind
  locale: AgentLocale
}

/**
 * The MCP / CLI / Skills entry page. The URL pins the language: `/zh/…` renders
 * zh-CN, `/ja/…` Japanese, and `/…` English, whatever the visitor stored
 * before. Switching language navigates to that language's URL.
 */
export function AgentPage(props: AgentPageProps) {
  const navigate = useNavigate()
  const pinned: LandingLang = props.locale
  const kind = props.kind

  const langHref = useCallback(
    (next: LandingLang) => AGENT_PATHS[next][kind],
    [kind]
  )
  const onLangChange = useCallback(
    (next: LandingLang) => {
      void navigate({ href: langHref(next) })
    },
    [langHref, navigate]
  )

  return (
    <LandingLangProvider
      lang={pinned}
      onLangChange={onLangChange}
      langHref={langHref}
    >
      <AgentPageView kind={props.kind} locale={props.locale} />
    </LandingLangProvider>
  )
}

function AgentPageView(props: AgentPageProps) {
  const { lang, copy } = useLanding()
  const page = AGENT_PAGES[props.locale][props.kind]
  const [hostId, setHostId] = useState<AgentHostId>('claude')

  // app-main.tsx (applyPageMetadata) owns <title> and head tags for all 12
  // Agent URLs; managing document.title here would overwrite outbound routes.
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

  return (
    <div className='omc js'>
      <DownloadProvider page='tool'>
        <IconSprite />
        <a className='skip' href='#cn-main'>
          {copy.skip}
        </a>
        <CnNav anchorBase='/' current='tools' />
        <main id='cn-main'>
          <section className='agent-hero'>
            <div className='hero-glow' aria-hidden='true' />
            <div className='wrap'>
              <span className='agent-badge'>{page.badge}</span>
              <h1 className='h1'>{page.h1}</h1>
              <p className='agent-sub'>{page.subtitle}</p>
              <AgentKindTabs
                current={props.kind}
                paths={AGENT_PATHS[props.locale]}
                label={page.kindAria}
                labels={{
                  mcp: page.kindMcp,
                  cli: page.kindCli,
                  skills: page.kindSkills,
                }}
              />
              <AgentInstall
                kind={props.kind}
                page={page}
                hostId={hostId}
                onHostChange={setHostId}
              />
            </div>
          </section>

          {props.kind === 'mcp' && (
            <section className='sec' id='mcp-tools'>
              <div className='wrap'>
                <div className='sec-head'>
                  <h2 className='h2'>{page.mcpSection.title}</h2>
                  <p className='lead'>{page.mcpSection.lead}</p>
                </div>
                <AgentMcpPanel page={page} />
              </div>
            </section>
          )}

          <section className='sec sec-tight'>
            <div className='wrap'>
              <div className='agent-track-bridge'>
                <span className='agent-track-bridge-label'>
                  {page.trackBridge.label}
                </span>
                <div className='agent-track-bridge-links'>
                  {page.trackBridge.links.map((item) => (
                    <Link
                      key={item.kind}
                      className='agent-track-link'
                      to={AGENT_PATHS[props.locale][item.kind]}
                    >
                      <span className='agent-track-link-copy'>
                        <b>{item.title}</b>
                        <span>{item.summary}</span>
                      </span>
                      <Icon name='right' />
                    </Link>
                  ))}
                </div>
              </div>
            </div>
          </section>

          {props.kind === 'cli' && (
            <section className='sec sec-tight'>
              <div className='wrap'>
                <div className='sec-head'>
                  <h2 className='h2'>{page.diagTitle}</h2>
                  <p className='lead'>{page.diagLead}</p>
                </div>
                <AgentDiagnostics page={page} hostId={hostId} />
              </div>
            </section>
          )}

          {props.kind === 'skills' && (
            <section className='sec sec-tight'>
              <div className='wrap'>
                <div className='sec-head'>
                  <h2 className='h2'>{page.catalogTitle}</h2>
                  <p className='lead'>{page.catalogLead}</p>
                </div>
                <AgentSkillCatalog page={page} hostId={hostId} />
              </div>
            </section>
          )}

          {props.kind !== 'cli' && (
            <section className='sec sec-tight'>
              <div className='wrap'>
                <div className='sec-head'>
                  <h2 className='h2'>{page.compatTitle}</h2>
                  <p className='lead'>{page.compatLead}</p>
                </div>
                <div className='agent-flow'>
                  <div className='agent-flow-col'>
                    {AGENT_FLOW_HOSTS.map((host) => (
                      <div className='agent-chip' key={host.id}>
                        <i aria-hidden='true'>
                          <AgentBrandIcon brand={host.id} size={18} />
                        </i>
                        <span>{host.label}</span>
                      </div>
                    ))}
                  </div>
                  <div className='agent-hub'>
                    <span className='agent-hub-logo'>
                      <img src='/logo.svg' alt='' />
                    </span>
                    <b>{page.hubTitle}</b>
                    <small>{page.hubSub}</small>
                  </div>
                  <div className='agent-flow-col end'>
                    {page.flowCaps.map((cap) => {
                      let offset = 0
                      const bodyNodes = cap.body
                        .split(/(--[a-z0-9-]+)/gi)
                        .map((part) => {
                          const tokenKey = `${cap.title}-${offset}-${part}`
                          offset += part.length
                          return part.startsWith('--') ? (
                            <code className='agent-flag' key={tokenKey}>
                              {part}
                            </code>
                          ) : (
                            part
                          )
                        })
                      return (
                        <div className='agent-cap' key={cap.title}>
                          <Icon name='spark' />
                          <span>
                            <b>{cap.title}</b>
                            <span>{bodyNodes}</span>
                          </span>
                        </div>
                      )
                    })}
                  </div>
                </div>
                <div className='agent-flow-labels'>
                  <span>{page.flowLabels.agents}</span>
                  <span>{page.flowLabels.hub}</span>
                  <span>{page.flowLabels.caps}</span>
                </div>
              </div>
            </section>
          )}

          {props.kind !== 'mcp' && (
            <section className='sec sec-tight'>
              <div className='wrap'>
                <div className='sec-head'>
                  <h2 className='h2'>{page.coreTitle}</h2>
                  <p className='lead'>{page.coreLead}</p>
                </div>
                <AgentCards cards={page.cards} />
              </div>
            </section>
          )}

          <section className='sec sec-tight'>
            <div className='wrap'>
              <div className='sec-head'>
                <h2 className='h2'>{page.tryTitle}</h2>
              </div>
              <AgentTry page={page} />
            </div>
          </section>

          <section className='sec sec-tight'>
            <div className='wrap'>
              <div className='sec-head'>
                <h2 className='h2'>{page.faqTitle}</h2>
              </div>
              <div className='faq-list agent-faq'>
                {page.faq.map((item) => (
                  <details key={item.q}>
                    <summary>
                      {item.q}
                      <span className='pm'>
                        <Icon name='plus' />
                      </span>
                    </summary>
                    <p>{item.a}</p>
                  </details>
                ))}
              </div>
            </div>
          </section>

          <section className='sec sec-tight'>
            <div className='wrap'>
              <div className='agent-cta'>
                <div>
                  <h3>{page.ctaTitle}</h3>
                  <p>{page.ctaBody}</p>
                </div>
                <div className='agent-cta-actions'>
                  <a className='btn agent-btn-secondary' href='/agents.md'>
                    {page.agentsGuideLabel}
                  </a>
                  <Link className='btn btn-primary' to='/keys'>
                    {page.ctaButton}
                    <Icon name='right' />
                  </Link>
                </div>
              </div>
            </div>
          </section>
        </main>
        <CnFooter anchorBase='/' />
      </DownloadProvider>
    </div>
  )
}
