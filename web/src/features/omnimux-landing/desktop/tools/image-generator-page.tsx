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
import { IMAGE_GENERATOR_PAGES } from './catalog-content'
import { STANDALONE_TOOL_PATHS, TOOLS_HUB_PATHS } from './catalog-paths'
import {
  buildImageSubmitPayload,
  clearToolDraft,
  fetchLiveImageModels,
  filterImageGeneratorModels,
  readToolDraft,
  resolveImageModelGroup,
  resolveImageToolSchema,
  saveToolDraft,
  screenSelectedFilesForControl,
  validateImageReferenceCount,
  type ReferenceCountIssue,
} from './lib/image-tool-models'
import { TOOL_LOCALES, type ToolLocale } from './paths'

const DRAFT_STORAGE_KEY = 'omnimux_tool_draft_image_gen'

interface SelectedRefFile {
  id: string
  file: File
  previewUrl: string
}

const PARAM_KEY_LABELS: Record<string, Record<ToolLocale, string>> = {
  aspect_ratio: {
    en: 'Aspect ratio',
    'zh-CN': '画幅比例',
    'zh-TW': '畫幅比例',
    ja: 'アスペクト比',
    es: 'Proporción',
    id: 'Rasio aspek',
  },
  ratio: {
    en: 'Aspect ratio',
    'zh-CN': '画幅比例',
    'zh-TW': '畫幅比例',
    ja: 'アスペクト比',
    es: 'Proporción',
    id: 'Rasio aspek',
  },
  resolution: {
    en: 'Resolution',
    'zh-CN': '输出分辨率',
    'zh-TW': '輸出解析度',
    ja: '解像度',
    es: 'Resolución',
    id: 'Resolusi',
  },
  image_size: {
    en: 'Resolution',
    'zh-CN': '输出分辨率',
    'zh-TW': '輸出解析度',
    ja: '解像度',
    es: 'Resolución',
    id: 'Resolusi',
  },
  quality_tier: {
    en: 'Resolution tier',
    'zh-CN': '画质档位',
    'zh-TW': '畫質檔位',
    ja: '解像度',
    es: 'Nivel',
    id: 'Resolusi',
  },
  output_format: {
    en: 'Output format',
    'zh-CN': '输出格式',
    'zh-TW': '輸出格式',
    ja: '出力形式',
    es: 'Formato',
    id: 'Format output',
  },
  format: {
    en: 'Output format',
    'zh-CN': '输出格式',
    'zh-TW': '輸出格式',
    ja: '出力形式',
    es: 'Formato',
    id: 'Format output',
  },
  n: {
    en: 'Images per run',
    'zh-CN': '生成张数',
    'zh-TW': '生成張數',
    ja: '生成枚数',
    es: 'Imágenes',
    id: 'Jumlah gambar',
  },
  count: {
    en: 'Images per run',
    'zh-CN': '生成张数',
    'zh-TW': '生成張數',
    ja: '生成枚数',
    es: 'Imágenes',
    id: 'Jumlah gambar',
  },
  quality: {
    en: 'Quality',
    'zh-CN': '图像质量',
    'zh-TW': '影像品質',
    ja: '画質',
    es: 'Calidad',
    id: 'Kualitas',
  },
  background: {
    en: 'Background',
    'zh-CN': '背景设置',
    'zh-TW': '背景設定',
    ja: '背景',
    es: 'Fondo',
    id: 'Latar belakang',
  },
  size: {
    en: 'Size',
    'zh-CN': '输出尺寸',
    'zh-TW': '輸出尺寸',
    ja: 'サイズ',
    es: 'Tamaño',
    id: 'Ukuran',
  },
  version: {
    en: 'Model version',
    'zh-CN': '版本',
    'zh-TW': '版本',
    ja: 'バージョン',
    es: 'Versión',
    id: 'Versi',
  },
  complexity: {
    en: 'Detail level',
    'zh-CN': '细节复杂度',
    'zh-TW': '細節複雜度',
    ja: 'ディテール',
    es: 'Complejidad',
    id: 'Detail',
  },
  thinking_level: {
    en: 'Reasoning depth',
    'zh-CN': '思考深度',
    'zh-TW': '思考深度',
    ja: '推論深度',
    es: 'Profundidad',
    id: 'Kedalaman',
  },
  media_resolution: {
    en: 'Reference resolution',
    'zh-CN': '参考图解析度',
    'zh-TW': '參考圖解析度',
    ja: '参照解像度',
    es: 'Resolución de referencia',
    id: 'Resolusi referensi',
  },
}

const OPTION_LABELS: Record<string, Record<ToolLocale, string>> = {
  auto: {
    en: 'Auto',
    'zh-CN': '自动',
    'zh-TW': '自動',
    ja: '自動',
    es: 'Auto',
    id: 'Otomatis',
  },
  opaque: {
    en: 'Opaque',
    'zh-CN': '纯色背景',
    'zh-TW': '不透明背景',
    ja: '不透明',
    es: 'Opaco',
    id: 'Buram',
  },
  transparent: {
    en: 'Transparent',
    'zh-CN': '透明背景',
    'zh-TW': '透明背景',
    ja: '透過',
    es: 'Transparente',
    id: 'Transparan',
  },
}

function controlLabel(control: ParamControl, locale: ToolLocale): string {
  return PARAM_KEY_LABELS[control.key]?.[locale] ?? control.labelKey
}

function optionText(
  value: string,
  labelKey: string | undefined,
  locale: ToolLocale
): string {
  return OPTION_LABELS[value]?.[locale] ?? labelKey ?? value
}

function refCountIssueText(
  issue: ReferenceCountIssue,
  locale: ToolLocale
): string {
  if (issue.code === 'too_many') {
    const map: Record<ToolLocale, string> = {
      en: `Please keep ${issue.max} or fewer reference images.`,
      'zh-CN': `参考图最多不能超过 ${issue.max} 张。`,
      'zh-TW': `參考圖最多不可超過 ${issue.max} 張。`,
      ja: `参照画像は最大 ${issue.max} 枚までです。`,
      es: `Mantén como máximo ${issue.max} imágenes de referencia.`,
      id: `Maksimal ${issue.max} gambar referensi.`,
    }
    return map[locale]
  }
  const map: Record<ToolLocale, string> = {
    en: `This model requires at least ${issue.min} reference image(s).`,
    'zh-CN': `当前模型至少需要上传 ${issue.min} 张参考图。`,
    'zh-TW': `此模型至少需要上傳 ${issue.min} 張參考圖。`,
    ja: `このモデルには最低 ${issue.min} 枚の参照画像が必要です。`,
    es: `Este modelo requiere al menos ${issue.min} imagen(es) de referencia.`,
    id: `Model ini memerlukan minimal ${issue.min} gambar referensi.`,
  }
  return map[locale]
}

function removeRefAriaLabel(fileName: string, locale: ToolLocale): string {
  const map: Record<ToolLocale, string> = {
    en: `Remove ${fileName}`,
    'zh-CN': `移除 ${fileName}`,
    'zh-TW': `移除 ${fileName}`,
    ja: `${fileName} を削除`,
    es: `Quitar ${fileName}`,
    id: `Hapus ${fileName}`,
  }
  return map[locale]
}

function mediaIssueText(
  issue: MediaSelectionIssue,
  locale: ToolLocale
): string {
  if (issue.code === 'too_many') {
    const map: Record<ToolLocale, string> = {
      en: `Selected files exceed the model limit of ${issue.limit}. Extra files were skipped.`,
      'zh-CN': `参考图数量超出当前模型上限（最多 ${issue.limit} 张），多余文件已跳过。`,
      'zh-TW': `參考圖數量超過模型上限（最多 ${issue.limit} 張），其餘已略過。`,
      ja: `参照画像の上限（最大 ${issue.limit} 枚）を超えたため一部をスキップしました。`,
      es: `Se superó el límite de ${issue.limit} imágenes; las adicionales se omitieron.`,
      id: `Jumlah file melebihi batas ${issue.limit} gambar; sisanya dilewati.`,
    }
    return map[locale]
  }
  if (issue.code === 'too_large') {
    const sizeMb = Math.max(1, Math.round(issue.limitBytes / (1024 * 1024)))
    const map: Record<ToolLocale, string> = {
      en: `Each reference file must be ${sizeMb} MB or smaller.`,
      'zh-CN': `单张参考图大小不能超过 ${sizeMb} MB。`,
      'zh-TW': `單張參考圖不可超過 ${sizeMb} MB。`,
      ja: `参照画像1枚あたりの上限は ${sizeMb} MB です。`,
      es: `Cada archivo debe pesar como máximo ${sizeMb} MB.`,
      id: `Ukuran maksimal setiap file adalah ${sizeMb} MB.`,
    }
    return map[locale]
  }
  const map: Record<ToolLocale, string> = {
    en: `Unsupported file format (${issue.mimeType || 'unknown'}).`,
    'zh-CN': `不支持的文件格式（${issue.mimeType || '未知类型'}）。`,
    'zh-TW': `不支援的檔案格式（${issue.mimeType || '未知類型'}）。`,
    ja: `未対応のファイル形式です（${issue.mimeType || '不明'}）。`,
    es: `Formato no compatible (${issue.mimeType || 'desconocido'}).`,
    id: `Format file tidak didukung (${issue.mimeType || 'tidak dikenal'}).`,
  }
  return map[locale]
}

function StudioProductArtwork(props: { variant: 'sketch' | 'rendered' }) {
  const glowId = useId()
  if (props.variant === 'sketch') {
    return (
      <svg viewBox='0 0 600 450' width='100%' height='100%'>
        <rect width='600' height='450' fill='var(--panel-2)' />
        <rect
          x='235'
          y='135'
          width='130'
          height='190'
          rx='18'
          fill='none'
          stroke='var(--hair-3)'
          strokeWidth='2.5'
        />
        <rect
          x='275'
          y='96'
          width='50'
          height='39'
          rx='6'
          fill='none'
          stroke='var(--hair-3)'
          strokeWidth='2.5'
        />
        <line
          x1='170'
          y1='325'
          x2='430'
          y2='325'
          stroke='var(--hair-2)'
          strokeWidth='2'
        />
      </svg>
    )
  }

  return (
    <svg viewBox='0 0 600 450' width='100%' height='100%'>
      <defs>
        <radialGradient id={glowId} cx='50%' cy='38%' r='52%'>
          <stop offset='0%' stopColor='var(--violet)' stopOpacity='0.36' />
          <stop offset='100%' stopColor='var(--ink)' stopOpacity='0' />
        </radialGradient>
      </defs>
      <rect width='600' height='450' fill='var(--ink)' />
      <rect width='600' height='450' fill={`url(#${glowId})`} />
      <ellipse cx='300' cy='340' rx='138' ry='22' fill='var(--panel-2)' />
      <rect x='235' y='135' width='130' height='190' rx='18' fill='var(--fg)' />
      <rect
        x='275'
        y='96'
        width='50'
        height='39'
        rx='6'
        fill='var(--panel-3)'
      />
      <rect
        x='255'
        y='195'
        width='90'
        height='72'
        rx='8'
        fill='var(--panel-2)'
      />
    </svg>
  )
}

export interface ImageGeneratorPageProps {
  locale: ToolLocale
}

/** Public `/tools/ai-image-generator` page backed by existing `/pg/images/*` gateway APIs. */
export function ImageGeneratorPage(props: ImageGeneratorPageProps) {
  const navigate = useNavigate()
  const langHref = useCallback(
    (next: LandingLang) => STANDALONE_TOOL_PATHS[next].aiImageGenerator,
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
      <ImageGeneratorView locale={props.locale} />
    </LandingLangProvider>
  )
}

function ImageGeneratorView(props: ImageGeneratorPageProps) {
  const { lang, copy } = useLanding()
  const navigate = useNavigate()
  const page = IMAGE_GENERATOR_PAGES[props.locale]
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
  const [prompt, setPrompt] = useState(page.presets[0]?.prompt ?? '')
  const [params, setParams] = useState<PlaygroundParams>({})
  const [refFiles, setRefFiles] = useState<SelectedRefFile[]>([])
  const [formError, setFormError] = useState('')
  const [uploadingRefs, setUploadingRefs] = useState(false)
  const [dragActive, setDragActive] = useState(false)

  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const nextRefId = useRef(0)
  const refUrlsRef = useRef<SelectedRefFile[]>([])
  refUrlsRef.current = refFiles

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
      for (const item of refUrlsRef.current) {
        URL.revokeObjectURL(item.previewUrl)
      }
    }
  }, [])

  const loadCatalog = useCallback(async (isCancelled?: () => boolean) => {
    setCatalogStatus('loading')
    try {
      const catalog = await fetchLiveImageModels()
      if (isCancelled?.()) return

      const filtered = filterImageGeneratorModels(catalog.models)
      setModels(filtered)
      setUsableGroup(catalog.usableGroup)
      setGroupRatio(catalog.groupRatio)

      const draft = readToolDraft(DRAFT_STORAGE_KEY)
      const matchedDraftModel = draft
        ? filtered.find((m) => m.model_name === draft.modelId)
        : undefined
      const initialModel = matchedDraftModel ?? filtered[0]
      if (initialModel) {
        const resolved = resolveImageToolSchema(initialModel, false)
        const baseDefaults = defaultParams(resolved.schema)
        if (matchedDraftModel && draft) {
          clearToolDraft(DRAFT_STORAGE_KEY)
          setSelectedModelId(draft.modelId)
          setPrompt(draft.prompt)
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
    return resolveImageToolSchema(selectedModel, refFiles.length > 0)
  }, [selectedModel, refFiles.length])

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
      const nextResolved = resolveImageToolSchema(nextModel, false)
      setParams(defaultParams(nextResolved.schema))

      const maxCount = nextResolved.mediaControl?.maxCount
      let kept = refFiles
      if (!nextResolved.mediaControl) {
        for (const item of refFiles) URL.revokeObjectURL(item.previewUrl)
        kept = []
        setRefFiles([])
      } else if (maxCount !== undefined && refFiles.length > maxCount) {
        kept = refFiles.slice(0, maxCount)
        for (const dropped of refFiles.slice(maxCount)) {
          URL.revokeObjectURL(dropped.previewUrl)
        }
        setRefFiles(kept)
      }
      const screenIssue = screenSelectedFilesForControl(
        nextResolved.mediaControl,
        kept.map((item) => item.file)
      )
      setFormError(screenIssue ? mediaIssueText(screenIssue, props.locale) : '')
    },
    [generation, models, props.locale, refFiles]
  )

  const handleSelectFiles = useCallback(
    (fileList: FileList | null) => {
      if (!fileList || fileList.length === 0 || !resolvedSchema?.mediaControl) {
        return
      }
      const media = resolvedSchema.mediaControl
      const { accepted, issue } = screenMediaSelection(
        {
          accept: acceptTypes(media.accept),
          maxCount: media.maxCount,
          maxBytes: media.maxBytes,
        },
        refFiles.length,
        [...fileList]
      )
      setFormError(issue ? mediaIssueText(issue, props.locale) : '')
      if (accepted.length === 0) return

      setRefFiles((prev) => [
        ...prev,
        ...accepted.map((file) => {
          nextRefId.current += 1
          return {
            id: `ref-${nextRefId.current}`,
            file,
            previewUrl: URL.createObjectURL(file),
          }
        }),
      ])
    },
    [props.locale, refFiles.length, resolvedSchema]
  )

  const removeRefFile = useCallback((id: string) => {
    setRefFiles((prev) => {
      const target = prev.find((item) => item.id === id)
      if (target) URL.revokeObjectURL(target.previewUrl)
      return prev.filter((item) => item.id !== id)
    })
    setFormError('')
  }, [])

  const updateParam = useCallback(
    (key: string, value: string | number | boolean) => {
      setParams((prev) => ({ ...prev, [key]: value }))
    },
    []
  )

  const handleSubmit = useCallback(
    async (event: React.FormEvent) => {
      event.preventDefault()
      if (!selectedModel || !resolvedSchema) return

      const trimmedPrompt = prompt.trim()
      if (!trimmedPrompt) {
        setFormError(page.promptEmptyError)
        return
      }
      if (authenticated || refFiles.length > 0) {
        const refIssue = validateImageReferenceCount(
          selectedModel,
          refFiles.length
        )
        if (refIssue) {
          setFormError(refCountIssueText(refIssue, props.locale))
          return
        }
        if (refFiles.length > 0) {
          const mediaIssue = screenSelectedFilesForControl(
            resolvedSchema.mediaControl,
            refFiles.map((item) => item.file)
          )
          if (mediaIssue) {
            setFormError(mediaIssueText(mediaIssue, props.locale))
            return
          }
        }
      }
      if (generation.error || generation.task?.status === 'failed') {
        generation.reset()
      }
      setFormError('')

      if (!authenticated) {
        saveToolDraft(DRAFT_STORAGE_KEY, {
          modelId: selectedModel.model_name,
          prompt: trimmedPrompt,
          params,
        })
        void navigate({
          href: `/sign-in?redirect=${encodeURIComponent(page.path)}`,
        })
        return
      }

      try {
        let uploadedUrls: string[] = []
        if (refFiles.length > 0) {
          setUploadingRefs(true)
          const urls: string[] = []
          for (const item of refFiles) {
            const res = await transport.uploadReference(item.file)
            urls.push(res.url)
          }
          uploadedUrls = urls
          setUploadingRefs(false)
        }

        const effectiveSchema = resolveImageToolSchema(
          selectedModel,
          uploadedUrls.length > 0
        )
        const payload = buildImageSubmitPayload(
          selectedModel,
          effectiveSchema.schema,
          effectiveSchema.operation,
          { ...params, prompt: trimmedPrompt },
          uploadedUrls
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
        setUploadingRefs(false)
        setFormError(getServerErrorMessage(err, page.statusFailed))
      }
    },
    [
      authenticated,
      generation,
      groupRatio,
      navigate,
      page.path,
      page.promptEmptyError,
      page.statusFailed,
      params,
      prompt,
      props.locale,
      refFiles,
      resolvedSchema,
      selectedModel,
      transport,
      usableGroup,
    ]
  )

  const activeTask = generation.task
  const isBusy =
    uploadingRefs ||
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
  const promptControl = resolvedSchema?.schema.controls.find(
    (c) => c.key === 'prompt'
  )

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
                      <div className='tool-gen-field'>
                        <label
                          className='tool-field-label'
                          htmlFor='img-gen-model'
                        >
                          <span>{page.modelLabel}</span>
                          <span className='tool-field-hint'>
                            {page.modelHint}
                          </span>
                        </label>
                        <select
                          id='img-gen-model'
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
                      </div>

                      <div
                        className='tool-gen-presets'
                        role='group'
                        aria-label={page.presetsLabel}
                      >
                        {page.presets.map((preset) => (
                          <button
                            key={preset.id}
                            type='button'
                            className='btn btn-ghost btn-sm'
                            onClick={() => {
                              setPrompt(preset.prompt)
                              setFormError('')
                            }}
                          >
                            {preset.label}
                          </button>
                        ))}
                      </div>

                      <div className='tool-gen-field'>
                        <label
                          className='tool-field-label'
                          htmlFor='img-gen-prompt'
                        >
                          <span>{page.promptLabel}</span>
                          {promptControl?.maxChars ? (
                            <span className='tool-field-hint'>
                              {prompt.length} / {promptControl.maxChars}
                            </span>
                          ) : null}
                        </label>
                        <textarea
                          id='img-gen-prompt'
                          className='tool-textarea'
                          rows={4}
                          maxLength={promptControl?.maxChars}
                          placeholder={page.promptPlaceholder}
                          value={prompt}
                          onChange={(event) => {
                            setPrompt(event.target.value)
                            if (formError) setFormError('')
                          }}
                        />
                      </div>

                      {mediaControl ? (
                        <div
                          className={`tool-ref-slot${dragActive ? ' active' : ''}`}
                          onDragOver={(event) => {
                            event.preventDefault()
                            setDragActive(true)
                          }}
                          onDragLeave={() => setDragActive(false)}
                          onDrop={(event) => {
                            event.preventDefault()
                            setDragActive(false)
                            handleSelectFiles(event.dataTransfer.files)
                          }}
                        >
                          <div className='tool-ref-head'>
                            <div>
                              <span className='tool-ref-title'>
                                {page.referenceTitle}
                              </span>
                              <span className='tool-field-hint'>
                                {mediaControl.maxCount !== undefined
                                  ? page.referenceLimit.replace(
                                      '{max}',
                                      String(mediaControl.maxCount)
                                    )
                                  : ''}
                                {mediaControl.maxBytes !== undefined
                                  ? ` (${page.referenceSizeLimit.replace(
                                      '{size}',
                                      String(
                                        Math.round(
                                          mediaControl.maxBytes / (1024 * 1024)
                                        )
                                      )
                                    )})`
                                  : ''}
                              </span>
                            </div>
                            <input
                              ref={fileInputRef}
                              type='file'
                              className='sr-only'
                              aria-label={page.referencePick}
                              accept={
                                mediaControl.accept ||
                                'image/png,image/jpeg,image/webp'
                              }
                              multiple={(mediaControl.maxCount ?? 2) > 1}
                              onChange={(event) => {
                                handleSelectFiles(event.target.files)
                                event.target.value = ''
                              }}
                            />
                            <button
                              type='button'
                              className='btn btn-ghost btn-sm'
                              onClick={() => fileInputRef.current?.click()}
                            >
                              {page.referencePick}
                            </button>
                          </div>

                          {refFiles.length > 0 ? (
                            <div className='tool-ref-list'>
                              {refFiles.map((item) => (
                                <div className='tool-ref-item' key={item.id}>
                                  <img
                                    src={item.previewUrl}
                                    alt={item.file.name}
                                  />
                                  <button
                                    type='button'
                                    aria-label={removeRefAriaLabel(
                                      item.file.name,
                                      props.locale
                                    )}
                                    className='tool-ref-remove'
                                    onClick={() => removeRefFile(item.id)}
                                  >
                                    <Icon name='x' />
                                  </button>
                                </div>
                              ))}
                            </div>
                          ) : null}
                        </div>
                      ) : (
                        <div className='tool-note-box'>
                          {page.textOnlyNotice}
                        </div>
                      )}

                      {resolvedSchema.parameterControls.length > 0 ? (
                        <div className='tool-gen-grid'>
                          {resolvedSchema.parameterControls.map((control) => {
                            const id = `img-param-${control.key}`
                            const rawValue = params[control.key]
                            if (
                              control.options &&
                              control.options.length >= 2
                            ) {
                              const currentVal = String(
                                rawValue ?? control.defaultValue ?? ''
                              )
                              return (
                                <div
                                  className='tool-gen-field'
                                  key={control.key}
                                >
                                  <label
                                    className='tool-field-label'
                                    htmlFor={id}
                                  >
                                    <span>
                                      {controlLabel(control, props.locale)}
                                    </span>
                                  </label>
                                  <select
                                    id={id}
                                    className='tool-select'
                                    value={currentVal}
                                    onChange={(event) =>
                                      updateParam(
                                        control.key,
                                        control.numeric
                                          ? Number(event.target.value)
                                          : event.target.value
                                      )
                                    }
                                  >
                                    {control.options.map((opt) => (
                                      <option key={opt.value} value={opt.value}>
                                        {optionText(
                                          opt.value,
                                          opt.labelKey,
                                          props.locale
                                        )}
                                      </option>
                                    ))}
                                  </select>
                                </div>
                              )
                            }
                            if (control.kind === 'switch') {
                              const checked = Boolean(
                                rawValue ?? control.defaultValue
                              )
                              return (
                                <label
                                  className='tool-switch-row'
                                  htmlFor={id}
                                  key={control.key}
                                >
                                  <span>
                                    {controlLabel(control, props.locale)}
                                  </span>
                                  <input
                                    id={id}
                                    type='checkbox'
                                    checked={checked}
                                    onChange={(event) =>
                                      updateParam(
                                        control.key,
                                        event.target.checked
                                      )
                                    }
                                  />
                                </label>
                              )
                            }
                            if (control.kind === 'slider') {
                              const numVal = Number(
                                rawValue ?? control.defaultValue ?? 0
                              )
                              return (
                                <div
                                  className='tool-gen-field'
                                  key={control.key}
                                >
                                  <label
                                    className='tool-field-label'
                                    htmlFor={id}
                                  >
                                    <span>
                                      {controlLabel(control, props.locale)}
                                    </span>
                                    <span className='tool-field-hint'>
                                      {numVal}
                                    </span>
                                  </label>
                                  <input
                                    id={id}
                                    type='range'
                                    min={control.min ?? 1}
                                    max={control.max ?? 4}
                                    step={control.step ?? 1}
                                    value={numVal}
                                    onChange={(event) =>
                                      updateParam(
                                        control.key,
                                        Number(event.target.value)
                                      )
                                    }
                                  />
                                </div>
                              )
                            }
                            return null
                          })}
                        </div>
                      ) : null}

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

                  {activeTask?.status === 'succeeded' &&
                  activeTask.media.length > 0 ? (
                    <div className='tool-result-grid'>
                      {activeTask.media.map((media, index) => (
                        <div className='tool-result-card' key={media.url}>
                          <img
                            src={media.url}
                            alt={`${page.h1} ${index + 1}`}
                          />
                          <div className='tool-result-actions'>
                            <a
                              href={media.url}
                              download={`omnimux-image-${index + 1}.png`}
                              target='_blank'
                              rel='noreferrer'
                              className='btn btn-primary btn-sm'
                            >
                              <Icon name='dl' />
                              {page.downloadResult}
                            </a>
                            <Link
                              to={
                                STANDALONE_TOOL_PATHS[props.locale]
                                  .complianceTagger
                              }
                              className='btn btn-ghost btn-sm'
                            >
                              <Icon name='shield' />
                              {page.tagResultCta}
                            </Link>
                          </div>
                        </div>
                      ))}
                    </div>
                  ) : (
                    <>
                      <BeforeAfterCompare
                        beforeLabel={page.previewBeforeLabel}
                        afterLabel={page.previewAfterLabel}
                        sliderAriaLabel={page.previewSliderAria}
                        beforeNode={<StudioProductArtwork variant='sketch' />}
                        afterNode={<StudioProductArtwork variant='rendered' />}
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
