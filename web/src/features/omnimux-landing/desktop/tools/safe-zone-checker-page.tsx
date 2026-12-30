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
import { toast } from 'sonner'

import { syncChatwootLocale } from '@/lib/chatwoot'

import '../assets/cn/fonts/smiley/result.css'
import safeZoneSampleImg from '../assets/tools/safe-zone-sample.webp'
import '../desktop-cn.css'
import './tools.css'
import { DownloadProvider } from '../components/cn/download'
import { CnFooter } from '../components/cn/footer'
import { Icon, IconSprite } from '../components/cn/icons'
import { CnNav } from '../components/cn/nav'
import { LandingLangProvider, landingLangOption, useLanding } from '../i18n'
import type { LandingLang } from '../i18n/types'
import { STANDALONE_TOOL_PATHS, TOOLS_HUB_PATHS } from './catalog-paths'
import {
  classifySafeZoneFile,
  computeSafeBox,
  SAFE_ZONE_CANVAS_HEIGHT,
  SAFE_ZONE_CANVAS_WIDTH,
  SAFE_ZONE_PRESET_ORDER,
  type SafeZonePresetId,
} from './lib/safe-zone'
import {
  drawSafeZoneOverlay,
  renderSafeZonePreviewCanvas,
  renderSafeZoneTemplateCanvas,
} from './lib/safe-zone-canvas'
import { TOOL_LOCALES, type ToolLocale } from './paths'
import { SAFE_ZONE_PAGES } from './safe-zone-content'

export interface SafeZoneCheckerPageProps {
  locale: ToolLocale
}

/** Browser-local 9:16 safe zone previewer and transparent 1080x1920 PNG exporter. */
export function SafeZoneCheckerPage(props: SafeZoneCheckerPageProps) {
  const navigate = useNavigate()
  const langHref = useCallback(
    (next: LandingLang) => STANDALONE_TOOL_PATHS[next].safeZone,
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
      <SafeZoneCheckerView locale={props.locale} />
    </LandingLangProvider>
  )
}

function downloadCanvasPng(canvas: HTMLCanvasElement, filename: string) {
  const dataUrl = canvas.toDataURL('image/png')
  const link = document.createElement('a')
  link.href = dataUrl
  link.download = filename
  link.click()
}

function SafeZoneCheckerView(props: SafeZoneCheckerPageProps) {
  const { lang, copy } = useLanding()
  const page = SAFE_ZONE_PAGES[props.locale]
  const tool = copy.toolPage

  const [presetId, setPresetId] = useState<SafeZonePresetId>('tiktok-organic')
  const [showZone, setShowZone] = useState(true)
  const [showUi, setShowUi] = useState(true)
  const [opacity, setOpacity] = useState(65)
  const [fit, setFit] = useState<'cover' | 'contain'>('cover')
  const [dragActive, setDragActive] = useState(false)
  const [customType, setCustomType] = useState<'image' | 'video' | null>(null)
  const [objectUrl, setObjectUrl] = useState<string | null>(null)
  const [fileDims, setFileDims] = useState({
    w: SAFE_ZONE_CANVAS_WIDTH,
    h: SAFE_ZONE_CANVAS_HEIGHT,
  })
  const [isPlaying, setIsPlaying] = useState(true)

  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const sampleImageRef = useRef<HTMLImageElement | null>(null)
  const overlayCanvasRef = useRef<HTMLCanvasElement | null>(null)
  const imageRef = useRef<HTMLImageElement | null>(null)
  const videoRef = useRef<HTMLVideoElement | null>(null)
  const objectUrlRef = useRef<string | null>(null)

  objectUrlRef.current = objectUrl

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

  useEffect(() => {
    return () => {
      if (objectUrlRef.current) {
        URL.revokeObjectURL(objectUrlRef.current)
        objectUrlRef.current = null
      }
    }
  }, [])

  useEffect(() => {
    const canvas = overlayCanvasRef.current
    const ctx = canvas?.getContext('2d')
    if (!ctx) return
    drawSafeZoneOverlay(ctx, {
      presetId,
      showZone,
      showUi,
      opacity: opacity / 100,
      templateMode: false,
    })
  }, [opacity, presetId, showUi, showZone])

  const handleFile = useCallback(
    (file: File | undefined) => {
      if (!file) return
      const kind = classifySafeZoneFile(file.type)
      if (!kind) {
        toast.error(page.errUnsupportedType)
        return
      }
      if (objectUrlRef.current) {
        URL.revokeObjectURL(objectUrlRef.current)
      }
      const nextUrl = URL.createObjectURL(file)
      objectUrlRef.current = nextUrl
      setObjectUrl(nextUrl)
      setCustomType(kind)
      setIsPlaying(kind === 'video')
    },
    [page.errUnsupportedType]
  )

  const handleReset = useCallback(() => {
    if (objectUrlRef.current) {
      URL.revokeObjectURL(objectUrlRef.current)
      objectUrlRef.current = null
    }
    const video = videoRef.current
    if (video) {
      video.pause()
    }
    setObjectUrl(null)
    setCustomType(null)
    setIsPlaying(false)
    setFileDims({
      w: SAFE_ZONE_CANVAS_WIDTH,
      h: SAFE_ZONE_CANVAS_HEIGHT,
    })
  }, [])

  const handleTogglePlay = useCallback(() => {
    const video = videoRef.current
    if (!video) return
    if (video.paused) {
      void video.play().catch(() => {
        setIsPlaying(false)
      })
      setIsPlaying(true)
    } else {
      video.pause()
      setIsPlaying(false)
    }
  }, [])

  const handleExportTemplate = useCallback(() => {
    try {
      const canvas = renderSafeZoneTemplateCanvas(presetId, opacity / 100)
      downloadCanvasPng(canvas, `${presetId}-safe-zone-1080x1920.png`)
      toast.success(page.toastTemplateDone)
    } catch {
      toast.error(page.toastExportFailed)
    }
  }, [opacity, page.toastExportFailed, page.toastTemplateDone, presetId])

  const handleExportPreview = useCallback(() => {
    try {
      let source: CanvasImageSource | null = null
      let sourceWidth = SAFE_ZONE_CANVAS_WIDTH
      let sourceHeight = SAFE_ZONE_CANVAS_HEIGHT

      if (customType === null) {
        const sampleImg = sampleImageRef.current
        if (!sampleImg || !sampleImg.complete || sampleImg.naturalWidth === 0) {
          toast.error(page.toastExportFailed)
          return
        }
        source = sampleImg
        sourceWidth = sampleImg.naturalWidth
        sourceHeight = sampleImg.naturalHeight
      } else if (customType === 'image' && imageRef.current) {
        if (!imageRef.current.complete || imageRef.current.naturalWidth === 0) {
          toast.error(page.toastExportFailed)
          return
        }
        source = imageRef.current
        sourceWidth = imageRef.current.naturalWidth
        sourceHeight = imageRef.current.naturalHeight
      } else if (customType === 'video' && videoRef.current) {
        if (
          videoRef.current.readyState < 2 ||
          videoRef.current.videoWidth === 0
        ) {
          toast.error(page.toastExportFailed)
          return
        }
        source = videoRef.current
        sourceWidth = videoRef.current.videoWidth
        sourceHeight = videoRef.current.videoHeight
      }

      const canvas = renderSafeZonePreviewCanvas({
        source,
        sourceWidth,
        sourceHeight,
        fit,
        overlayCanvas: overlayCanvasRef.current,
      })
      downloadCanvasPng(canvas, `${presetId}-preview-1080x1920.png`)
      toast.success(page.toastPreviewDone)
    } catch {
      toast.error(page.toastExportFailed)
    }
  }, [
    customType,
    fit,
    page.toastExportFailed,
    page.toastPreviewDone,
    presetId,
  ])

  const box = computeSafeBox(presetId)

  return (
    <div className='omc js'>
      <DownloadProvider page='tool'>
        <IconSprite />
        <a className='skip' href='#cn-main'>
          {copy.skip}
        </a>
        <CnNav anchorBase='/' current='tools' />
        <main id='cn-main'>
          <section className='tool sz-hero'>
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

          <section className='tool-sec sz-bench-sec'>
            <div className='wrap'>
              <div className='sz-grid'>
                <div className='sz-card sz-stage-card'>
                  <div
                    className={`sz-phone-frame${dragActive ? ' drag' : ''}`}
                    role='button'
                    tabIndex={0}
                    aria-label={page.uploadAria}
                    onClick={() => fileInputRef.current?.click()}
                    onKeyDown={(event) => {
                      if (event.key === 'Enter' || event.key === ' ') {
                        event.preventDefault()
                        fileInputRef.current?.click()
                      }
                    }}
                    onDragOver={(event) => {
                      event.preventDefault()
                      setDragActive(true)
                    }}
                    onDragLeave={(event) => {
                      if (
                        event.currentTarget.contains(
                          event.relatedTarget as Node | null
                        )
                      ) {
                        return
                      }
                      setDragActive(false)
                    }}
                    onDrop={(event) => {
                      event.preventDefault()
                      setDragActive(false)
                      handleFile(event.dataTransfer.files[0])
                    }}
                  >
                    <div
                      className={`sz-media-layer${fit === 'contain' ? ' contain' : ''}`}
                    >
                      {customType === null && (
                        <img
                          ref={sampleImageRef}
                          src={safeZoneSampleImg}
                          alt=''
                          width={SAFE_ZONE_CANVAS_WIDTH}
                          height={SAFE_ZONE_CANVAS_HEIGHT}
                          decoding='async'
                        />
                      )}
                      {customType === 'image' && objectUrl && (
                        <img
                          ref={imageRef}
                          src={objectUrl}
                          alt=''
                          onError={() => {
                            toast.error(page.errUnsupportedType)
                            handleReset()
                          }}
                          onLoad={(event) => {
                            const target = event.currentTarget
                            setFileDims({
                              w: target.naturalWidth || SAFE_ZONE_CANVAS_WIDTH,
                              h:
                                target.naturalHeight || SAFE_ZONE_CANVAS_HEIGHT,
                            })
                          }}
                        />
                      )}
                      {customType === 'video' && objectUrl && (
                        <video
                          ref={videoRef}
                          src={objectUrl}
                          playsInline
                          muted
                          loop
                          autoPlay
                          onPlay={() => setIsPlaying(true)}
                          onPause={() => setIsPlaying(false)}
                          onError={() => {
                            toast.error(page.errUnsupportedType)
                            handleReset()
                          }}
                          onLoadedMetadata={(event) => {
                            const target = event.currentTarget
                            setFileDims({
                              w: target.videoWidth || SAFE_ZONE_CANVAS_WIDTH,
                              h: target.videoHeight || SAFE_ZONE_CANVAS_HEIGHT,
                            })
                            void target.play().catch(() => {
                              setIsPlaying(false)
                            })
                          }}
                        />
                      )}
                    </div>
                    <canvas
                      ref={overlayCanvasRef}
                      className='sz-overlay-canvas'
                      width={SAFE_ZONE_CANVAS_WIDTH}
                      height={SAFE_ZONE_CANVAS_HEIGHT}
                    />
                    <div className='sz-phone-notch' aria-hidden='true' />
                  </div>

                  <div className='sz-stage-bar'>
                    <div
                      className='sz-fit-group'
                      role='group'
                      aria-label={page.fitAria}
                    >
                      <button
                        type='button'
                        aria-pressed={fit === 'cover'}
                        onClick={() => setFit('cover')}
                      >
                        {page.fitCover}
                      </button>
                      <button
                        type='button'
                        aria-pressed={fit === 'contain'}
                        onClick={() => setFit('contain')}
                      >
                        {page.fitContain}
                      </button>
                    </div>
                    {customType === 'video' && (
                      <button
                        type='button'
                        className='btn btn-sm btn-ghost'
                        onClick={handleTogglePlay}
                      >
                        {isPlaying ? page.pauseVideo : page.playVideo}
                      </button>
                    )}
                    <span className='sz-file-meta'>
                      {fileDims.w}×{fileDims.h}
                    </span>
                  </div>
                </div>

                <div className='sz-card sz-ctrl-card'>
                  <div className='sz-ctrl-group'>
                    <div className='sz-ctrl-label'>
                      <span>{page.presetLabel}</span>
                    </div>
                    <div
                      className='sz-preset-tabs'
                      role='group'
                      aria-label={page.presetLabel}
                    >
                      {SAFE_ZONE_PRESET_ORDER.map((id) => (
                        <button
                          key={id}
                          type='button'
                          className='sz-preset-tab'
                          data-preset={id}
                          aria-pressed={presetId === id}
                          onClick={() => setPresetId(id)}
                        >
                          {page.presetNames[id]}
                        </button>
                      ))}
                    </div>
                  </div>

                  <div className='sz-metrics' aria-live='polite'>
                    <div className='sz-metric'>
                      <span>{page.metricTop}</span>
                      <strong>{box.top}px</strong>
                    </div>
                    <div className='sz-metric'>
                      <span>{page.metricBottom}</span>
                      <strong>{box.bottom}px</strong>
                    </div>
                    <div className='sz-metric'>
                      <span>{page.metricLeft}</span>
                      <strong>{box.left}px</strong>
                    </div>
                    <div className='sz-metric'>
                      <span>{page.metricRight}</span>
                      <strong>{box.right}px</strong>
                    </div>
                    <div className='sz-metric sz-metric-core'>
                      <span>{page.metricSafe}</span>
                      <strong>
                        {box.w}×{box.h}
                      </strong>
                    </div>
                  </div>

                  <div className='sz-ctrl-group'>
                    <div className='sz-toggles-row'>
                      <button
                        type='button'
                        className='sz-toggle-btn'
                        aria-pressed={showZone}
                        onClick={() => setShowZone((prev) => !prev)}
                      >
                        <span>{page.toggleZone}</span>
                        <span className='sz-pill-sw' aria-hidden='true' />
                      </button>
                      <button
                        type='button'
                        className='sz-toggle-btn'
                        aria-pressed={showUi}
                        onClick={() => setShowUi((prev) => !prev)}
                      >
                        <span>{page.toggleUi}</span>
                        <span className='sz-pill-sw' aria-hidden='true' />
                      </button>
                    </div>
                    <div className='sz-ctrl-label'>
                      <label htmlFor='sz-opacity-range'>
                        {page.opacityLabel}
                      </label>
                      <span className='sz-mono-val'>{opacity}%</span>
                    </div>
                    <input
                      id='sz-opacity-range'
                      className='sz-slider'
                      type='range'
                      min={20}
                      max={90}
                      value={opacity}
                      onChange={(event) =>
                        setOpacity(Number(event.target.value))
                      }
                    />
                  </div>

                  <div className='sz-divider' />

                  <div className='sz-ctrl-group'>
                    <input
                      ref={fileInputRef}
                      type='file'
                      className='sr-only'
                      tabIndex={-1}
                      aria-hidden='true'
                      accept='image/png,image/jpeg,image/webp,video/mp4,video/quicktime,video/webm'
                      onChange={(event) => {
                        handleFile(event.target.files?.[0])
                        event.target.value = ''
                      }}
                    />
                    <div className='sz-upload-row'>
                      <button
                        type='button'
                        className='btn btn-ghost btn-sm'
                        onClick={() => fileInputRef.current?.click()}
                      >
                        {page.uploadBtn}
                      </button>
                      {customType !== null && (
                        <button
                          type='button'
                          className='btn btn-ghost btn-sm'
                          onClick={handleReset}
                        >
                          {page.resetBtn}
                        </button>
                      )}
                      <span className='sz-upload-hint'>{page.uploadHint}</span>
                    </div>
                  </div>

                  <div className='sz-cta-row'>
                    <button
                      type='button'
                      className='btn btn-primary'
                      onClick={handleExportTemplate}
                    >
                      <Icon name='dl' />
                      <span>{page.downloadTemplate}</span>
                    </button>
                    <button
                      type='button'
                      className='btn btn-ghost'
                      onClick={handleExportPreview}
                    >
                      {page.downloadPreview}
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </section>

          <section className='tool-sec'>
            <div className='wrap'>
              <div className='sz-bridge-card'>
                <div className='sz-bridge-copy'>
                  <h2 className='h2'>{page.bridgeTitle}</h2>
                  <p>{page.bridgeBody}</p>
                </div>
                <div className='sz-bridge-btns'>
                  <Link className='btn btn-primary' to='/ai-influencer-studio'>
                    {page.bridgePrimary}
                  </Link>
                  <Link
                    className='btn btn-ghost'
                    to={STANDALONE_TOOL_PATHS[props.locale].complianceTagger}
                  >
                    {page.bridgeSecondary}
                  </Link>
                </div>
              </div>
            </div>
          </section>

          <section className='tool-sec'>
            <div className='wrap'>
              <h2 className='h2'>{page.tableTitle}</h2>
              <div className='sz-table-wrap'>
                <table className='sz-table'>
                  <thead>
                    <tr>
                      <th>{page.thPreset}</th>
                      <th>{page.metricTop}</th>
                      <th>{page.metricBottom}</th>
                      <th>{page.metricLeft}</th>
                      <th>{page.metricRight}</th>
                      <th>{page.metricSafe}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {SAFE_ZONE_PRESET_ORDER.map((id) => {
                      const rowBox = computeSafeBox(id)
                      return (
                        <tr key={id}>
                          <td>{page.presetNames[id]}</td>
                          <td className='sz-mono'>{rowBox.top}px</td>
                          <td className='sz-mono'>{rowBox.bottom}px</td>
                          <td className='sz-mono'>{rowBox.left}px</td>
                          <td className='sz-mono'>{rowBox.right}px</td>
                          <td className='sz-safe-col'>
                            {rowBox.w}×{rowBox.h}px
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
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
