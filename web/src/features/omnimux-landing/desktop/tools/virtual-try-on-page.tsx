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
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'

import { useGeneration } from '@/features/model-playground/hooks/use-generation'
import {
  acceptTypes,
  screenMediaSelection,
  type MediaSelectionIssue,
} from '@/features/model-playground/lib/media-validation'
import { defaultParams } from '@/features/model-playground/lib/param-schema'
import { GatewayTransport } from '@/features/model-playground/transport'
import type {
  ParamControl,
  PlaygroundParams,
} from '@/features/model-playground/types'
import type { PricingModel } from '@/features/pricing/types'
import { syncChatwootLocale } from '@/lib/chatwoot'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import '../assets/cn/fonts/smiley/result.css'
import '../desktop-cn.css'
import './tools.css'
import { DownloadProvider } from '../components/cn/download'
import { CnFooter } from '../components/cn/footer'
import { Icon, IconSprite } from '../components/cn/icons'
import { CnNav } from '../components/cn/nav'
import { LandingLangProvider, landingLangOption, useLanding } from '../i18n'
import type { LandingLang } from '../i18n/types'
import { BeforeAfterCompare } from './before-after-compare'
import { VIRTUAL_TRY_ON_PAGES } from './catalog-content'
import { STANDALONE_TOOL_PATHS, TOOLS_HUB_PATHS } from './catalog-paths'
import {
  buildImageSubmitPayload,
  clearToolDraft,
  fetchLiveImageModels,
  filterTryOnModels,
  readToolDraft,
  resolveImageModelGroup,
  resolveImageToolSchema,
  saveToolDraft,
  screenSelectedFilesForControl,
  validateImageReferenceCount,
} from './lib/image-tool-models'
import { TOOL_LOCALES, type ToolLocale } from './paths'

const DRAFT_STORAGE_KEY = 'omnimux_tool_draft_virtual_tryon'

type TryOnMode = 'single' | 'outfit'

interface SlotFile {
  file: File
  previewUrl: string
}

function buildTryOnPrompt(mode: TryOnMode, stylingNote: string): string {
  const baseInstruction =
    mode === 'outfit'
      ? 'Virtual outfit try-on: Dress the person shown in the first reference image in the complete outfit from the second reference image. Preserve the person identity, facial features, hair, pose, body proportions, and background studio lighting faithfully, rendering realistic fabric drape, tailoring seams, and natural shadows.'
      : 'Virtual single-garment try-on: Replace the corresponding upper or main garment on the person in the first reference image with the garment from the second reference image. Preserve the person identity, facial features, pose, non-target clothing, and studio lighting faithfully with natural fabric texture and realistic fit.'

  const trimmed = stylingNote.trim()
  if (!trimmed) return baseInstruction
  return `${baseInstruction} Styling note: ${trimmed}`
}

function findRatioControl(controls: ParamControl[]): ParamControl | undefined {
  return controls.find(
    (control) =>
      (control.key === 'aspect_ratio' || control.key === 'ratio') &&
      Boolean(control.options && control.options.length >= 2)
  )
}

function isLandscapeRatio(value: string): boolean {
  const [wRaw, hRaw] = value.split(':')
  const w = Number(wRaw)
  const h = Number(hRaw)
  return Number.isFinite(w) && Number.isFinite(h) && w > h
}

function defaultParamsWithTryOnRatio(
  schemaControls: ParamControl[],
  baseDefaults: PlaygroundParams
): PlaygroundParams {
  const ratioControl = findRatioControl(schemaControls)
  if (!ratioControl?.options) return baseDefaults
  const hasPortraitRatio = ratioControl.options.some(
    (opt) => opt.value === '3:4'
  )
  if (!hasPortraitRatio) return baseDefaults
  return { ...baseDefaults, [ratioControl.key]: '3:4' }
}

function mediaIssueText(
  issue: MediaSelectionIssue,
  locale: ToolLocale
): string {
  if (issue.code === 'too_large') {
    const sizeMb = Math.max(1, Math.round(issue.limitBytes / (1024 * 1024)))
    const map: Record<ToolLocale, string> = {
      en: `Image must be ${sizeMb} MB or smaller.`,
      'zh-CN': `单张图片大小不能超过 ${sizeMb} MB。`,
      'zh-TW': `單張圖片不可超過 ${sizeMb} MB。`,
      ja: `画像サイズの上限は ${sizeMb} MB です。`,
      es: `Cada imagen debe pesar como máximo ${sizeMb} MB.`,
      id: `Ukuran gambar maksimal ${sizeMb} MB.`,
    }
    return map[locale]
  }
  const mimeType = issue.code === 'unsupported_type' ? issue.mimeType : ''
  const map: Record<ToolLocale, string> = {
    en: `Unsupported image format (${mimeType || 'unknown'}).`,
    'zh-CN': `不支持的图片格式（${mimeType || '未知类型'}）。`,
    'zh-TW': `不支援的圖片格式（${mimeType || '未知類型'}）。`,
    ja: `未対応の画像形式です（${mimeType || '不明'}）。`,
    es: `Formato de imagen no compatible (${mimeType || 'desconocido'}).`,
    id: `Format gambar tidak didukung (${mimeType || 'tidak dikenal'}).`,
  }
  return map[locale]
}

function StudioTryOnArtwork(props: { variant: 'before' | 'after' }) {
  const glowId = useId()
  if (props.variant === 'before') {
    return (
      <svg viewBox='0 0 450 600' width='100%' height='100%'>
        <rect width='450' height='600' fill='var(--panel-2)' />
        <circle cx='225' cy='150' r='44' fill='var(--hair-3)' />
        <path
          d='M140 218 L182 204 L268 204 L310 218 L296 292 L268 288 L268 430 L182 430 L182 288 L154 292 Z'
          fill='var(--fg-2)'
        />
        <rect x='186' y='430' width='34' height='110' fill='var(--panel-3)' />
        <rect x='230' y='430' width='34' height='110' fill='var(--panel-3)' />
      </svg>
    )
  }

  return (
    <svg viewBox='0 0 450 600' width='100%' height='100%'>
      <defs>
        <radialGradient id={glowId} cx='50%' cy='38%' r='54%'>
          <stop offset='0%' stopColor='var(--violet)' stopOpacity='0.34' />
          <stop offset='100%' stopColor='var(--ink)' stopOpacity='0' />
        </radialGradient>
      </defs>
      <rect width='450' height='600' fill='var(--ink)' />
      <rect width='450' height='600' fill={`url(#${glowId})`} />
      <circle cx='225' cy='150' r='44' fill='var(--hair-3)' />
      <path
        d='M134 218 L184 200 L225 266 L266 200 L316 218 L300 304 L272 300 L272 438 L178 438 L178 300 L150 304 Z'
        fill='var(--violet)'
      />
      <path d='M190 206 L225 270 L260 206 L225 328 Z' fill='var(--fg)' />
      <rect x='186' y='438' width='34' height='102' fill='var(--panel-3)' />
      <rect x='230' y='438' width='34' height='102' fill='var(--panel-3)' />
    </svg>
  )
}

export interface VirtualTryOnPageProps {
  locale: ToolLocale
}

/** Public `/tools/virtual-try-on` utility built on `/api/v1/files/upload/stream` + `/pg/images/edits`. */
export function VirtualTryOnPage(props: VirtualTryOnPageProps) {
  const navigate = useNavigate()
  const langHref = useCallback(
    (next: LandingLang) => STANDALONE_TOOL_PATHS[next].virtualTryOn,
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
      <VirtualTryOnView locale={props.locale} />
    </LandingLangProvider>
  )
}

function VirtualTryOnView(props: VirtualTryOnPageProps) {
  const { lang, copy } = useLanding()
  const navigate = useNavigate()
  const page = VIRTUAL_TRY_ON_PAGES[props.locale]
  const tool = copy.toolPage
  const user = useAuthStore((state) => state.auth.user)
  const authenticated = Boolean(user)

  const transport = useMemo(() => new GatewayTransport(), [])
  const generation = useGeneration({ transport })

  const [catalogStatus, setCatalogStatus] = useState<
    'loading' | 'ready' | 'error'
  >('loading')
  const [models, setModels] = useState<PricingModel[]>([])
  const [usableGroup, setUsableGroup] = useState<Record<string, string>>({})
  const [groupRatio, setGroupRatio] = useState<Record<string, number>>({})
  const [selectedModelId, setSelectedModelId] = useState('')
  const [mode, setMode] = useState<TryOnMode>('single')
  const [note, setNote] = useState('')
  const [params, setParams] = useState<PlaygroundParams>({})
  const [modelSlot, setModelSlot] = useState<SlotFile | null>(null)
  const [garmentSlot, setGarmentSlot] = useState<SlotFile | null>(null)
  const [modelDrag, setModelDrag] = useState(false)
  const [garmentDrag, setGarmentDrag] = useState(false)
  const [formError, setFormError] = useState('')
  const [uploading, setUploading] = useState(false)

  const modelInputRef = useRef<HTMLInputElement | null>(null)
  const garmentInputRef = useRef<HTMLInputElement | null>(null)
  const slotsRef = useRef<{ model: SlotFile | null; garment: SlotFile | null }>(
    { model: null, garment: null }
  )
  slotsRef.current = { model: modelSlot, garment: garmentSlot }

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
      if (slotsRef.current.model) {
        URL.revokeObjectURL(slotsRef.current.model.previewUrl)
      }
      if (slotsRef.current.garment) {
        URL.revokeObjectURL(slotsRef.current.garment.previewUrl)
      }
    }
  }, [])

  const loadCatalog = useCallback(async (isCancelled?: () => boolean) => {
    setCatalogStatus('loading')
    try {
      const catalog = await fetchLiveImageModels()
      if (isCancelled?.()) return

      const filtered = filterTryOnModels(catalog.models)
      setModels(filtered)
      setUsableGroup(catalog.usableGroup)
      setGroupRatio(catalog.groupRatio)

      const draft = readToolDraft(DRAFT_STORAGE_KEY)
      const matchedDraftModel = draft
        ? filtered.find((m) => m.model_name === draft.modelId)
        : undefined
      const initialModel = matchedDraftModel ?? filtered[0]

      if (initialModel) {
        const resolved = resolveImageToolSchema(initialModel, true)
        const baseDefaults = defaultParamsWithTryOnRatio(
          resolved.schema.controls,
          defaultParams(resolved.schema)
        )
        if (matchedDraftModel && draft) {
          clearToolDraft(DRAFT_STORAGE_KEY)
          setSelectedModelId(draft.modelId)
          setNote(draft.prompt)
          setMode(draft.mode === 'outfit' ? 'outfit' : 'single')
          setParams({ ...baseDefaults, ...draft.params })
        } else {
          setSelectedModelId(initialModel.model_name)
          setParams(baseDefaults)
        }
      }
      setCatalogStatus('ready')
    } catch {
      if (!isCancelled?.()) setCatalogStatus('error')
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    void loadCatalog(() => cancelled)
    return () => {
      cancelled = true
    }
  }, [loadCatalog])

  const selectedModel = useMemo(
    () =>
      models.find((item) => item.model_name === selectedModelId) ?? models[0],
    [models, selectedModelId]
  )

  const resolvedSchema = useMemo(() => {
    if (!selectedModel) return null
    return resolveImageToolSchema(selectedModel, true)
  }, [selectedModel])

  const ratioControl = useMemo(
    () =>
      resolvedSchema
        ? findRatioControl(resolvedSchema.parameterControls)
        : undefined,
    [resolvedSchema]
  )

  const handleModelChange = useCallback(
    (nextModelId: string) => {
      setSelectedModelId(nextModelId)
      if (generation.error || generation.task?.status === 'failed') {
        generation.reset()
      }
      const nextModel = models.find((item) => item.model_name === nextModelId)
      if (!nextModel) {
        setFormError('')
        return
      }
      const nextResolved = resolveImageToolSchema(nextModel, true)
      setParams(
        defaultParamsWithTryOnRatio(
          nextResolved.schema.controls,
          defaultParams(nextResolved.schema)
        )
      )
      const selectedFiles = [modelSlot?.file, garmentSlot?.file].filter(
        (file): file is File => Boolean(file)
      )
      const screenIssue = screenSelectedFilesForControl(
        nextResolved.mediaControl,
        selectedFiles
      )
      setFormError(screenIssue ? mediaIssueText(screenIssue, props.locale) : '')
    },
    [garmentSlot, generation, modelSlot, models, props.locale]
  )

  const handlePickSlotFile = useCallback(
    (target: 'model' | 'garment', fileList: FileList | null) => {
      if (!fileList || fileList.length === 0) return
      const file = fileList[0]
      const media = resolvedSchema?.mediaControl
      const { accepted, issue } = screenMediaSelection(
        {
          accept: acceptTypes(media?.accept),
          maxCount: 1,
          maxBytes: media?.maxBytes,
        },
        0,
        [file]
      )
      if (issue) {
        setFormError(mediaIssueText(issue, props.locale))
        return
      }
      if (accepted.length === 0) return

      setFormError('')
      const nextEntry: SlotFile = {
        file: accepted[0],
        previewUrl: URL.createObjectURL(accepted[0]),
      }
      if (target === 'model') {
        setModelSlot((prev) => {
          if (prev) URL.revokeObjectURL(prev.previewUrl)
          return nextEntry
        })
      } else {
        setGarmentSlot((prev) => {
          if (prev) URL.revokeObjectURL(prev.previewUrl)
          return nextEntry
        })
      }
    },
    [props.locale, resolvedSchema]
  )

  const clearSlot = useCallback((target: 'model' | 'garment') => {
    if (target === 'model') {
      setModelSlot((prev) => {
        if (prev) URL.revokeObjectURL(prev.previewUrl)
        return null
      })
    } else {
      setGarmentSlot((prev) => {
        if (prev) URL.revokeObjectURL(prev.previewUrl)
        return null
      })
    }
    setFormError('')
  }, [])

  const handleSubmit = useCallback(
    async (event: React.FormEvent) => {
      event.preventDefault()
      if (!selectedModel || !resolvedSchema) return

      if (!authenticated) {
        saveToolDraft(DRAFT_STORAGE_KEY, {
          modelId: selectedModel.model_name,
          prompt: note.trim(),
          params,
          mode,
        })
        void navigate({
          href: `/sign-in?redirect=${encodeURIComponent(page.path)}`,
        })
        return
      }

      if (!modelSlot || !garmentSlot) {
        setFormError(page.missingBothError)
        return
      }
      const refIssue = validateImageReferenceCount(selectedModel, 2)
      if (refIssue) {
        setFormError(page.statusFailed)
        return
      }
      const mediaIssue = screenSelectedFilesForControl(
        resolvedSchema.mediaControl,
        [modelSlot.file, garmentSlot.file]
      )
      if (mediaIssue) {
        setFormError(mediaIssueText(mediaIssue, props.locale))
        return
      }
      if (generation.error || generation.task?.status === 'failed') {
        generation.reset()
      }
      setFormError('')

      try {
        setUploading(true)
        const modelUpload = await transport.uploadReference(modelSlot.file)
        const garmentUpload = await transport.uploadReference(garmentSlot.file)
        setUploading(false)

        const fullPrompt = buildTryOnPrompt(mode, note)
        const payload = buildImageSubmitPayload(
          selectedModel,
          resolvedSchema.schema,
          resolvedSchema.operation,
          { ...params, prompt: fullPrompt },
          [modelUpload.url, garmentUpload.url]
        )
        const group = resolveImageModelGroup(
          selectedModel,
          usableGroup,
          groupRatio
        )
        clearToolDraft(DRAFT_STORAGE_KEY)
        await generation.submit(
          selectedModel.model_name,
          payload,
          'image',
          group
        )
      } catch (err) {
        setUploading(false)
        setFormError(getServerErrorMessage(err, page.statusFailed))
      }
    },
    [
      authenticated,
      garmentSlot,
      generation,
      groupRatio,
      mode,
      modelSlot,
      navigate,
      note,
      page.missingBothError,
      page.path,
      page.statusFailed,
      params,
      props.locale,
      resolvedSchema,
      selectedModel,
      transport,
      usableGroup,
    ]
  )

  const activeTask = generation.task
  const isBusy =
    uploading ||
    generation.submitting ||
    activeTask?.status === 'queued' ||
    activeTask?.status === 'running'
  const submissionError =
    formError ||
    (generation.error
      ? getServerErrorMessage(generation.error, page.statusFailed)
      : '') ||
    (activeTask?.status === 'failed'
      ? activeTask.failReason || page.statusFailed
      : '')

  const mediaControl = resolvedSchema?.mediaControl ?? null
  const sizeLimitNote =
    mediaControl?.maxBytes !== undefined
      ? page.sizeLimitHint.replace(
          '{size}',
          String(Math.max(1, Math.round(mediaControl.maxBytes / (1024 * 1024))))
        )
      : ''

  let statusText = ''
  if (isBusy) {
    statusText =
      activeTask?.status === 'queued' ? page.statusQueued : page.statusRunning
  } else if (activeTask?.status === 'succeeded') {
    statusText = page.statusSucceeded
  }

  let submitButtonLabel = page.signInToGenerate
  if (isBusy) {
    submitButtonLabel = page.submittingLabel
  } else if (authenticated) {
    submitButtonLabel = page.submitLabel
  }

  const succeededResultUrl =
    activeTask?.status === 'succeeded' ? activeTask.media[0]?.url : undefined
  const activeRatioValue = ratioControl
    ? String(params[ratioControl.key] ?? ratioControl.defaultValue ?? '3:4')
    : '3:4'
  const compareAspectRatio = isLandscapeRatio(activeRatioValue) ? '4:3' : '3:4'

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
                <form
                  className='tagger-surface tool-gen-form'
                  onSubmit={handleSubmit}
                >
                  {catalogStatus === 'loading' ? (
                    <div className='tagger-empty'>{page.catalogLoading}</div>
                  ) : null}

                  {catalogStatus === 'error' ? (
                    <div className='tagger-empty'>
                      <p>{page.catalogError}</p>
                      <div className='tool-gen-retry'>
                        <button
                          type='button'
                          className='btn btn-ghost btn-sm'
                          onClick={() => void loadCatalog()}
                        >
                          {page.retryCatalog}
                        </button>
                      </div>
                    </div>
                  ) : null}

                  {catalogStatus === 'ready' && models.length === 0 ? (
                    <div className='tagger-empty'>{page.noModels}</div>
                  ) : null}

                  {catalogStatus === 'ready' &&
                  selectedModel &&
                  resolvedSchema ? (
                    <>
                      <div className='tagger-top-row'>
                        <div
                          className='tool-hub-tabs'
                          role='tablist'
                          aria-label={page.modeAria}
                        >
                          <button
                            type='button'
                            role='tab'
                            className='tool-hub-tab'
                            aria-selected={mode === 'single'}
                            onClick={() => setMode('single')}
                          >
                            {page.modeSingle}
                          </button>
                          <button
                            type='button'
                            role='tab'
                            className='tool-hub-tab'
                            aria-selected={mode === 'outfit'}
                            onClick={() => setMode('outfit')}
                          >
                            {page.modeOutfit}
                          </button>
                        </div>
                        {sizeLimitNote ? (
                          <span className='tool-field-hint'>
                            {sizeLimitNote}
                          </span>
                        ) : null}
                      </div>

                      <div className='tool-slot-grid'>
                        <div
                          className={`tool-slot-card${modelDrag ? ' active' : ''}`}
                          onDragOver={(event) => {
                            event.preventDefault()
                            setModelDrag(true)
                          }}
                          onDragLeave={() => setModelDrag(false)}
                          onDrop={(event) => {
                            event.preventDefault()
                            setModelDrag(false)
                            handlePickSlotFile(
                              'model',
                              event.dataTransfer.files
                            )
                          }}
                        >
                          <div className='tool-ref-title'>
                            {page.modelSlotTitle}
                          </div>
                          <span className='tool-field-hint'>
                            {page.modelSlotHint}
                          </span>
                          {modelSlot ? (
                            <div className='tool-slot-preview'>
                              <img
                                src={modelSlot.previewUrl}
                                alt={modelSlot.file.name}
                              />
                            </div>
                          ) : null}
                          <input
                            ref={modelInputRef}
                            type='file'
                            className='sr-only'
                            aria-label={page.modelPickLabel}
                            accept={
                              mediaControl?.accept ||
                              'image/png,image/jpeg,image/webp'
                            }
                            onChange={(event) => {
                              handlePickSlotFile('model', event.target.files)
                              event.target.value = ''
                            }}
                          />
                          <div className='tagger-actions'>
                            <button
                              type='button'
                              className='btn btn-ghost btn-sm'
                              onClick={() => modelInputRef.current?.click()}
                            >
                              {modelSlot
                                ? page.replaceLabel
                                : page.modelPickLabel}
                            </button>
                            {modelSlot ? (
                              <button
                                type='button'
                                className='btn btn-ghost btn-sm'
                                onClick={() => clearSlot('model')}
                              >
                                {page.removeLabel}
                              </button>
                            ) : null}
                          </div>
                        </div>

                        <div
                          className={`tool-slot-card${garmentDrag ? ' active' : ''}`}
                          onDragOver={(event) => {
                            event.preventDefault()
                            setGarmentDrag(true)
                          }}
                          onDragLeave={() => setGarmentDrag(false)}
                          onDrop={(event) => {
                            event.preventDefault()
                            setGarmentDrag(false)
                            handlePickSlotFile(
                              'garment',
                              event.dataTransfer.files
                            )
                          }}
                        >
                          <div className='tool-ref-title'>
                            {page.garmentSlotTitle}
                          </div>
                          <span className='tool-field-hint'>
                            {page.garmentSlotHint}
                          </span>
                          {garmentSlot ? (
                            <div className='tool-slot-preview'>
                              <img
                                src={garmentSlot.previewUrl}
                                alt={garmentSlot.file.name}
                              />
                            </div>
                          ) : null}
                          <input
                            ref={garmentInputRef}
                            type='file'
                            className='sr-only'
                            aria-label={page.garmentPickLabel}
                            accept={
                              mediaControl?.accept ||
                              'image/png,image/jpeg,image/webp'
                            }
                            onChange={(event) => {
                              handlePickSlotFile('garment', event.target.files)
                              event.target.value = ''
                            }}
                          />
                          <div className='tagger-actions'>
                            <button
                              type='button'
                              className='btn btn-ghost btn-sm'
                              onClick={() => garmentInputRef.current?.click()}
                            >
                              {garmentSlot
                                ? page.replaceLabel
                                : page.garmentPickLabel}
                            </button>
                            {garmentSlot ? (
                              <button
                                type='button'
                                className='btn btn-ghost btn-sm'
                                onClick={() => clearSlot('garment')}
                              >
                                {page.removeLabel}
                              </button>
                            ) : null}
                          </div>
                        </div>
                      </div>

                      <div className='tool-gen-grid'>
                        <div className='tool-gen-field'>
                          <label
                            className='tool-field-label'
                            htmlFor='tryon-model'
                          >
                            <span>{page.modelLabel}</span>
                          </label>
                          <select
                            id='tryon-model'
                            className='tool-select'
                            value={selectedModel.model_name}
                            onChange={(event) =>
                              handleModelChange(event.target.value)
                            }
                          >
                            {models.map((item) => (
                              <option
                                key={item.model_name}
                                value={item.model_name}
                              >
                                {item.display_name || item.model_name}
                              </option>
                            ))}
                          </select>
                          <span className='tool-field-hint'>
                            {page.modelHint}
                          </span>
                        </div>

                        {ratioControl?.options ? (
                          <div className='tool-gen-field'>
                            <label
                              className='tool-field-label'
                              htmlFor='tryon-ratio'
                            >
                              <span>{page.ratioLabel}</span>
                            </label>
                            <select
                              id='tryon-ratio'
                              className='tool-select'
                              value={String(
                                params[ratioControl.key] ??
                                  ratioControl.defaultValue ??
                                  '3:4'
                              )}
                              onChange={(event) =>
                                setParams((prev) => ({
                                  ...prev,
                                  [ratioControl.key]: event.target.value,
                                }))
                              }
                            >
                              {ratioControl.options.map((opt) => (
                                <option key={opt.value} value={opt.value}>
                                  {opt.value}
                                </option>
                              ))}
                            </select>
                          </div>
                        ) : null}
                      </div>

                      <div className='tool-gen-field'>
                        <label
                          className='tool-field-label'
                          htmlFor='tryon-note'
                        >
                          <span>{page.noteLabel}</span>
                        </label>
                        <textarea
                          id='tryon-note'
                          className='tool-textarea'
                          rows={2}
                          placeholder={page.notePlaceholder}
                          value={note}
                          onChange={(event) => setNote(event.target.value)}
                        />
                      </div>

                      {submissionError ? (
                        <div className='tool-error-banner' role='alert'>
                          {submissionError}
                        </div>
                      ) : null}

                      <div className='tagger-actions'>
                        <button
                          type='submit'
                          className='btn btn-primary'
                          disabled={isBusy}
                        >
                          {submitButtonLabel}
                        </button>
                      </div>
                    </>
                  ) : null}
                </form>

                <div className='tagger-surface'>
                  <div className='tagger-queue-head'>
                    <h2>{page.resultTitle}</h2>
                    {statusText ? (
                      <span className='tool-status-text'>{statusText}</span>
                    ) : null}
                  </div>

                  {succeededResultUrl ? (
                    <>
                      <BeforeAfterCompare
                        beforeLabel={page.previewBeforeLabel}
                        afterLabel={page.previewAfterLabel}
                        sliderAriaLabel={page.previewSliderAria}
                        aspectRatio={compareAspectRatio}
                        beforeSrc={modelSlot?.previewUrl}
                        afterSrc={succeededResultUrl}
                        beforeNode={
                          modelSlot ? undefined : (
                            <StudioTryOnArtwork variant='before' />
                          )
                        }
                      />
                      <div className='tool-result-actions'>
                        <a
                          href={succeededResultUrl}
                          download='omnimux-tryon.png'
                          target='_blank'
                          rel='noreferrer'
                          className='btn btn-primary btn-sm'
                        >
                          <Icon name='dl' />
                          {page.downloadResult}
                        </a>
                        <Link
                          to={
                            STANDALONE_TOOL_PATHS[props.locale].complianceTagger
                          }
                          className='btn btn-ghost btn-sm'
                        >
                          <Icon name='shield' />
                          {page.tagResultCta}
                        </Link>
                      </div>
                    </>
                  ) : (
                    <>
                      <BeforeAfterCompare
                        beforeLabel={page.previewBeforeLabel}
                        afterLabel={page.previewAfterLabel}
                        sliderAriaLabel={page.previewSliderAria}
                        aspectRatio={compareAspectRatio}
                        beforeNode={<StudioTryOnArtwork variant='before' />}
                        afterNode={<StudioTryOnArtwork variant='after' />}
                      />
                      <p className='tagger-local-note'>{page.resultEmpty}</p>
                    </>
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
