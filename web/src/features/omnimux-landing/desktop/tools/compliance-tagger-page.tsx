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
import { useCallback, useEffect, useRef, useState } from 'react'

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
import {
  COMPLIANCE_TAGGER_PAGES,
  type ComplianceTaggerPageContent,
} from './catalog-content'
import { STANDALONE_TOOL_PATHS, TOOLS_HUB_PATHS } from './catalog-paths'
import {
  applySyntheticPerformerTag,
  inspectSyntheticPerformerTag,
  type SupportedMediaFormat,
} from './lib/synthetic-performer-metadata'
import { TOOL_LOCALES, type ToolLocale } from './paths'

type TaggerMode = 'write' | 'inspect'

interface QueuedMediaFile {
  id: string
  name: string
  size: number
  mime: string
  rawBytes: Uint8Array
  outputBytes: Uint8Array | null
  format: SupportedMediaFormat | 'unsupported'
  compliant: boolean
  statusKind: 'ok' | 'warn' | 'err'
  statusText: string
}

export interface ComplianceTaggerPageProps {
  locale: ToolLocale
}

function formatByteCount(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function buildQueueRow(
  id: string,
  file: { name: string; size: number; type: string },
  bytes: Uint8Array,
  page: ComplianceTaggerPageContent
): QueuedMediaFile {
  const inspection = inspectSyntheticPerformerTag(bytes)
  let statusKind: QueuedMediaFile['statusKind'] = 'warn'
  let statusText = page.statusMissing
  if (inspection.format === 'unsupported') {
    statusKind = 'err'
    statusText = page.statusUnsupported
  } else if (inspection.compliant) {
    statusKind = 'ok'
    statusText = page.statusCompliant
  }
  return {
    id,
    name: file.name,
    size: file.size,
    mime: file.type,
    rawBytes: bytes,
    outputBytes: inspection.compliant ? bytes : null,
    format: inspection.format,
    compliant: inspection.compliant,
    statusKind,
    statusText,
  }
}

/** Browser-local Amazon AI synthetic-performer XMP/IPTC metadata tagger page. */
export function ComplianceTaggerPage(props: ComplianceTaggerPageProps) {
  const navigate = useNavigate()
  const langHref = useCallback(
    (next: LandingLang) => STANDALONE_TOOL_PATHS[next].complianceTagger,
    []
  )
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
      <ComplianceTaggerView locale={props.locale} />
    </LandingLangProvider>
  )
}

function ComplianceTaggerView(props: ComplianceTaggerPageProps) {
  const { lang, copy } = useLanding()
  const page = COMPLIANCE_TAGGER_PAGES[props.locale].complianceTagger
  const tool = copy.toolPage

  const [mode, setMode] = useState<TaggerMode>('write')
  const [queue, setQueue] = useState<QueuedMediaFile[]>([])
  const [dragActive, setDragActive] = useState(false)
  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const nextIdRef = useRef(0)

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

  const ingestFiles = useCallback(
    async (fileList: FileList | null) => {
      if (!fileList || fileList.length === 0) return
      const files = [...fileList]
      const added: QueuedMediaFile[] = []
      for (const file of files) {
        const buffer = await file.arrayBuffer()
        const bytes = new Uint8Array(buffer)
        nextIdRef.current += 1
        added.push(
          buildQueueRow(`media-${nextIdRef.current}`, file, bytes, page)
        )
      }
      setQueue((prev) => [...prev, ...added])
    },
    [page]
  )

  const handleRun = useCallback(() => {
    setQueue((prev) =>
      prev.map((row) => {
        if (row.format === 'unsupported') {
          return {
            ...row,
            statusKind: 'err',
            statusText: page.statusUnsupported,
          }
        }
        if (mode === 'inspect') {
          const check = inspectSyntheticPerformerTag(
            row.outputBytes ?? row.rawBytes
          )
          return {
            ...row,
            compliant: check.compliant,
            statusKind: check.compliant ? 'ok' : 'warn',
            statusText: check.compliant
              ? page.statusCompliant
              : page.statusMissing,
          }
        }
        try {
          const res = applySyntheticPerformerTag(row.rawBytes)
          return {
            ...row,
            outputBytes: res.bytes,
            compliant: res.verified,
            statusKind: 'ok',
            statusText: res.alreadyCompliant
              ? page.statusAlreadyCompliant
              : page.statusVerified,
          }
        } catch {
          return {
            ...row,
            statusKind: 'err',
            statusText: page.statusFailed,
          }
        }
      })
    )
  }, [mode, page])

  const handleDownload = useCallback((row: QueuedMediaFile) => {
    const payload = row.outputBytes
    if (!payload) return
    const copyBytes = new Uint8Array(payload)
    const blob = new Blob([copyBytes], {
      type: row.mime || 'application/octet-stream',
    })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `tagged-${row.name}`
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }, [])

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
                <Link to={TOOLS_HUB_PATHS[props.locale]}>
                  {tool.crumbTools}
                </Link>
                <span aria-hidden='true'>/</span>
                <span aria-current='page'>{page.h1}</span>
              </nav>
              <h1 className='h1'>{page.h1}</h1>
              <p className='tool-sub'>{page.subtitle}</p>
            </div>
          </section>

          <section className='tool-sec tool-tagger-sec'>
            <div className='wrap'>
              <div className='tagger-grid'>
                <div className='tagger-surface'>
                  <div className='tagger-top-row'>
                    <div
                      className='tool-hub-tabs'
                      role='tablist'
                      aria-label={page.h1}
                    >
                      <button
                        type='button'
                        role='tab'
                        className='tool-hub-tab'
                        aria-selected={mode === 'write'}
                        onClick={() => setMode('write')}
                      >
                        {page.modeWrite}
                      </button>
                      <button
                        type='button'
                        role='tab'
                        className='tool-hub-tab'
                        aria-selected={mode === 'inspect'}
                        onClick={() => setMode('inspect')}
                      >
                        {page.modeInspect}
                      </button>
                    </div>
                  </div>

                  <div
                    className={`tagger-drop${dragActive ? ' active' : ''}`}
                    onDragOver={(event) => {
                      event.preventDefault()
                      setDragActive(true)
                    }}
                    onDragLeave={() => setDragActive(false)}
                    onDrop={(event) => {
                      event.preventDefault()
                      setDragActive(false)
                      void ingestFiles(event.dataTransfer.files)
                    }}
                  >
                    <Icon name='shield' className='tagger-drop-icon' />
                    <div className='tagger-drop-title'>{page.dropTitle}</div>
                    <p className='tagger-drop-sub'>{page.dropSub}</p>
                    <input
                      ref={fileInputRef}
                      type='file'
                      className='sr-only'
                      aria-label={page.pickFiles}
                      accept='.jpg,.jpeg,.png,.mp4,.mov,.m4v,image/jpeg,image/png,video/mp4,video/quicktime'
                      multiple
                      onChange={(event) => {
                        void ingestFiles(event.target.files)
                        event.target.value = ''
                      }}
                    />
                    <button
                      type='button'
                      className='btn btn-ghost'
                      onClick={() => fileInputRef.current?.click()}
                    >
                      {page.pickFiles}
                    </button>
                  </div>

                  <div className='tagger-actions'>
                    <button
                      type='button'
                      className='btn btn-primary'
                      disabled={queue.length === 0}
                      onClick={handleRun}
                    >
                      {mode === 'write' ? page.runWrite : page.runInspect}
                    </button>
                    <button
                      type='button'
                      className='btn btn-ghost'
                      disabled={queue.length === 0}
                      onClick={() => setQueue([])}
                    >
                      {page.clearFiles}
                    </button>
                  </div>
                  <p className='tagger-local-note'>{page.localNotice}</p>
                </div>

                <div className='tagger-surface'>
                  <div className='tagger-queue-head'>
                    <h2>
                      {page.queueTitle} ({queue.length})
                    </h2>
                    <span>{page.targetTagLabel}</span>
                  </div>

                  {queue.length === 0 ? (
                    <div className='tagger-empty'>{page.emptyQueue}</div>
                  ) : (
                    <div className='tagger-table-wrap'>
                      <table className='tagger-table'>
                        <thead>
                          <tr>
                            <th>{page.colFile}</th>
                            <th>{page.colFormat}</th>
                            <th>{page.colStatus}</th>
                            <th>{page.colAction}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {queue.map((row) => (
                            <tr key={row.id}>
                              <td>
                                <span className='tagger-filename'>
                                  {row.name}
                                </span>
                                <span className='tagger-filesize'>
                                  {formatByteCount(row.size)}
                                </span>
                              </td>
                              <td>
                                {row.format === 'unsupported'
                                  ? '-'
                                  : row.format.toUpperCase()}
                              </td>
                              <td>
                                <span
                                  className={`tagger-status tagger-status-${row.statusKind}`}
                                >
                                  {row.statusText}
                                </span>
                              </td>
                              <td>
                                {row.outputBytes && row.compliant ? (
                                  <button
                                    type='button'
                                    className='btn btn-ghost btn-sm'
                                    onClick={() => handleDownload(row)}
                                  >
                                    <Icon name='dl' />
                                    {page.downloadFile}
                                  </button>
                                ) : (
                                  <span className='tagger-wait'>-</span>
                                )}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </div>
              </div>
            </div>
          </section>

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
                  <Link className='skill' key={item.href} to={item.href}>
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
