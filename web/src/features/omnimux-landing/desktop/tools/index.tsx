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
import { toast } from 'sonner'

import { syncChatwootLocale } from '@/lib/chatwoot'
import type { DownloadCtaIntent } from '@/lib/download-cta'
import { trackToolCtaClick, type ToolCtaClick } from '@/lib/growth-tracking'

import { AGENT_PATHS } from '../agent/content'
import '../assets/cn/fonts/smiley/result.css'
import '../desktop-cn.css'
import './tools.css'
import { ASSETS, type IconName } from '../components/cn/data'
import { DownloadProvider } from '../components/cn/download'
import { useDownload } from '../components/cn/download-context'
import { CnFooter } from '../components/cn/footer'
import { Icon, IconSprite } from '../components/cn/icons'
import { CnNav } from '../components/cn/nav'
import { LandingLangProvider, landingLangOption, useLanding } from '../i18n'
import type { LandingLang } from '../i18n/types'
import { ToolForm } from './components/tool-form'
import { TranscriptInspirationStrip } from './components/transcript-inspiration-strip'
import {
  TOOL_LOCALES,
  TOOL_PAGES,
  TOOL_PATHS,
  type ToolKind,
  type ToolLocale,
} from './content'
import type { ToolResult } from './lib/api'
import { useViralRecreateEntry } from './lib/workbench-handoff'

/** The related-links entry that falls back to the studio overview. */
const STUDIO_FALLBACK_PATH = '/ai-influencer-studio'
const TRANSCRIPT_CAP_ICONS: readonly IconName[] = [
  'clock',
  'subs',
  'spark',
  'flow',
  'dl',
]

const TOOL_DOWNLOAD_INTENT: DownloadCtaIntent = {
  cta_id: 'tool_result_download',
  cta_position: 'tool_result',
  cta_variant: 'inline',
}

export type TikTokToolPageProps = {
  kind: ToolKind
  locale: ToolLocale
  /** `?url=` prefill; never auto-submitted. */
  initialUrl?: string
}

/**
 * A TikTok tool page. The URL decides the language: `/zh/tools/…`,
 * `/zh-tw/tools/…`, `/ja/tools/…`, `/es/tools/…`, `/id/tools/…`, and
 * `/tools/…` (English), whatever was stored before.
 */
export function TikTokToolPage(props: TikTokToolPageProps) {
  const navigate = useNavigate()
  const pinned: LandingLang = props.locale
  const kind = props.kind

  const langHref = useCallback(
    (next: LandingLang) => TOOL_PATHS[next][kind],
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
      langs={TOOL_LOCALES}
      langHref={langHref}
    >
      <ToolPageView {...props} />
    </LandingLangProvider>
  )
}

function ToolPageView(props: TikTokToolPageProps) {
  const { lang, copy } = useLanding()
  const page = TOOL_PAGES[props.locale][props.kind]
  const tool = copy.toolPage
  // The parsed result is shown by the form and carried by the recreate band.
  const [resolved, setResolved] = useState<ToolResult | null>(null)
  const [pickedUrl, setPickedUrl] = useState<
    { url: string; nonce: number } | undefined
  >(undefined)
  useEffect(() => {
    setResolved(null)
    setPickedUrl(undefined)
  }, [props.kind])
  const handlePickUrl = useCallback((url: string) => {
    setPickedUrl({ url, nonce: Date.now() })
    const input = document.querySelector<HTMLInputElement>('#tool-url')
    input?.focus()
    document.querySelector('.tool-box')?.scrollIntoView({
      behavior: 'smooth',
      block: 'center',
    })
  }, [])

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

  const tabMeta = (item: ToolKind) => {
    if (item === 'video') {
      return { icon: 'video' as const, label: tool.kindVideo }
    }
    if (item === 'photo') {
      return { icon: 'img' as const, label: tool.kindPhoto }
    }
    if (item === 'avatar') {
      return { icon: 'user' as const, label: tool.kindAvatar }
    }
    return { icon: 'subs' as const, label: tool.kindTranscript }
  }

  return (
    <div className='omc js'>
      <DownloadProvider page='tool'>
        <IconSprite />
        <a className='skip' href='#cn-main'>
          {copy.skip}
        </a>
        <CnNav anchorBase='/' current='tools' />
        <main id='cn-main'>
          <section className='tool'>
            <div className='hero-glow' aria-hidden='true' />
            <div className='wrap'>
              <nav className='tool-crumb' aria-label={tool.crumbAria}>
                <Link to='/'>OmniMux</Link>
                <span aria-hidden='true'>/</span>
                <a href='/#tools'>{tool.crumbTools}</a>
                <span aria-hidden='true'>/</span>
                <span aria-current='page'>{page.h1}</span>
              </nav>
              <h1 className='h1'>{page.h1}</h1>
              <p className='tool-sub'>{page.subtitle}</p>
              <nav className='c-tabs tool-kind' aria-label={tool.kindAria}>
                {(['video', 'photo', 'transcript', 'avatar'] as const).map(
                  (item) => {
                    const tab = tabMeta(item)
                    return (
                      <Link
                        key={item}
                        to={TOOL_PATHS[props.locale][item]}
                        aria-current={item === props.kind ? 'page' : undefined}
                      >
                        <Icon name={tab.icon} />
                        {tab.label}
                      </Link>
                    )
                  }
                )}
              </nav>
              <ToolForm
                key={props.kind}
                kind={props.kind}
                locale={props.locale}
                initialUrl={props.initialUrl}
                externalUrl={pickedUrl}
                onResult={setResolved}
              />
            </div>
          </section>

          {props.kind === 'transcript' ? (
            <>
              <TranscriptInspirationStrip onPickUrl={handlePickUrl} />
              <section className='tool-sec'>
                <div className='wrap'>
                  <div className='tx-sec-head'>
                    <h2 className='h2'>{tool.transcriptCapsTitle}</h2>
                    <p className='tx-sec-sub'>{tool.transcriptCapsSub}</p>
                  </div>
                  <div className='tx-cap-grid'>
                    {tool.transcriptCaps.map((cap, index) => (
                      <article className='tx-cap-card' key={cap.title}>
                        <div className='tx-cap-icon' aria-hidden='true'>
                          <Icon name={TRANSCRIPT_CAP_ICONS[index] ?? 'spark'} />
                        </div>
                        <h3>{cap.title}</h3>
                        <p>{cap.body}</p>
                      </article>
                    ))}
                  </div>
                </div>
              </section>
            </>
          ) : null}

          <section className='tool-sec'>
            <div className='wrap'>
              <h2 className='h2'>{page.stepsTitle}</h2>
              <ol className='tool-steps'>
                {page.steps.map((step, index) => (
                  <li className='tool-step' key={step.title}>
                    <i>{String(index + 1).padStart(2, '0')}</i>
                    <h3>{step.title}</h3>
                    <p>{step.body}</p>
                  </li>
                ))}
              </ol>
            </div>
          </section>

          {props.kind === 'transcript' ? (
            <section className='tool-sec tool-sec-tight'>
              <div className='wrap'>
                <h2 className='h2'>{tool.transcriptWhoTitle}</h2>
                <div className='tx-who-grid'>
                  {tool.transcriptWho.map((item, index) => (
                    <article className='tx-who-card' key={item.title}>
                      <span className='tx-who-idx'>
                        {String(index + 1).padStart(2, '0')}
                      </span>
                      <div>
                        <h3>{item.title}</h3>
                        <p>{item.body}</p>
                      </div>
                    </article>
                  ))}
                </div>
              </div>
            </section>
          ) : null}

          <section className='tool-sec tool-sec-tight'>
            <div className='wrap'>
              {props.kind === 'avatar' ? (
                <ToolAvatarApiBand locale={props.locale} />
              ) : (
                <ToolRecreateBand
                  result={resolved}
                  kind={props.kind}
                  locale={props.locale}
                />
              )}
            </div>
          </section>

          <section className='tool-sec tool-sec-tight'>
            <div className='wrap'>
              <h2 className='h2'>{page.faqTitle}</h2>
              <div className='faq-list tool-faq'>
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
              <nav className='tool-rel' aria-label={tool.relatedAria}>
                {page.related.map((item) => (
                  <Link
                    className='skill'
                    key={item.href}
                    to={item.href}
                    onClick={
                      item.href === STUDIO_FALLBACK_PATH
                        ? () =>
                            trackToolCtaClick({
                              tool: props.kind,
                              locale: props.locale,
                              cta_id: 'studio_fallback',
                              cta_variant: 'conservative',
                              placement: 'footer',
                            })
                        : undefined
                    }
                  >
                    {item.label}
                  </Link>
                ))}
              </nav>
            </div>
          </section>
        </main>
        <CnFooter anchorBase='/' />
      </DownloadProvider>
    </div>
  )
}

export function ToolAvatarApiBand(props: { locale: ToolLocale }) {
  const tool = useLanding().copy.toolPage
  const docsLang =
    props.locale === 'zh-CN' || props.locale === 'zh-TW' ? 'zh' : 'en'
  const docsUrl = `https://docs.omnimux.ai/${docsLang}/api-reference/social-data/tiktok/user-profile`
  return (
    <div className='api-band'>
      <div>
        <h2 className='h2'>{tool.avatarApiTitle}</h2>
        <p>{tool.avatarApiBody}</p>
        <div className='api-band-btns'>
          <a
            className='btn btn-primary'
            href={docsUrl}
            target='_blank'
            rel='noopener noreferrer'
            onClick={() =>
              trackToolCtaClick({
                tool: 'avatar',
                locale: props.locale,
                cta_id: 'social_data_api',
                cta_variant: 'conservative',
                placement: 'inline_secondary',
              })
            }
          >
            {tool.avatarApiPrimary}
          </a>
          <Link
            className='btn btn-ghost'
            to={AGENT_PATHS[props.locale].cli}
            onClick={() =>
              trackToolCtaClick({
                tool: 'avatar',
                locale: props.locale,
                cta_id: 'cli_install',
                cta_variant: 'conservative',
                placement: 'inline_secondary',
              })
            }
          >
            {tool.avatarApiSecondary}
          </Link>
        </div>
      </div>
      <div className='code-card'>
        <div className='code-head'>
          <span>POST /v1/chat/completions</span>
          <span>tiktok-user</span>
        </div>
        <pre>
          <code>{`{
  "model": "tiktok-user",
  "messages": [{ "role": "user", "content": "." }],
  "uniqueId": "creator_handle"
}

// Upstream JSON passed through at top level
{
  "data": {
    "userInfo": {
      "user": { "avatarLarger": "https://.../1080x1080.jpeg" },
      "stats": { "followerCount": 12400000, "videoCount": 642 }
    }
  }
}`}</code>
        </pre>
      </div>
    </div>
  )
}

export function ToolRecreateBand(props: {
  result: ToolResult | null
  kind: ToolKind
  locale: ToolLocale
}) {
  const copy = useLanding().copy
  const tool = copy.toolPage
  const download = useDownload()
  const startRecreate = useViralRecreateEntry(props.result)
  const track = (
    cta_id: Extract<
      ToolCtaClick['cta_id'],
      'workbench_recreate' | 'desktop_download'
    >
  ) =>
    trackToolCtaClick({
      tool: props.kind,
      locale: props.locale,
      cta_id,
      cta_variant: 'conservative',
      placement: 'inline_secondary',
    })
  return (
    <div className='tool-cta'>
      <div>
        <h2 className='h2'>{tool.ctaTitle}</h2>
        <p>{tool.ctaBody}</p>
        <div className='tool-btns'>
          <Link
            className='btn btn-primary'
            to='/influencer'
            onClick={(event) => {
              const outcome = startRecreate(event)
              if (!outcome.ok) {
                toast.error(
                  tool.durationRange.replace('{duration}', outcome.duration)
                )
                return
              }
              track('workbench_recreate')
            }}
          >
            {tool.ctaStart}
          </Link>
          <button
            type='button'
            className='btn btn-ghost'
            onClick={() => {
              track('desktop_download')
              if (!download.downloadDirect(TOOL_DOWNLOAD_INTENT)) {
                download.open(undefined, TOOL_DOWNLOAD_INTENT)
              }
            }}
          >
            <Icon name='dl' />
            {copy.nav.download}
          </button>
        </div>
      </div>
      <div className='tool-pair'>
        <figure>
          <img
            src={ASSETS.serumPoster}
            alt=''
            loading='lazy'
            decoding='async'
          />
          <figcaption>{tool.ctaRef}</figcaption>
        </figure>
        <figure>
          <img src={ASSETS.polka} alt='' loading='lazy' decoding='async' />
          <figcaption>{tool.ctaMine}</figcaption>
        </figure>
      </div>
    </div>
  )
}
