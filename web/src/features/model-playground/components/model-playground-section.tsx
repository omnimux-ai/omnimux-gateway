import type { TFunction } from 'i18next'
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
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { formatCredits, usdToCredits } from '@/features/pricing/lib/credits'
import { getConfiguredGroupRatio } from '@/features/pricing/lib/model-helpers'
import { priceLadder } from '@/features/pricing/lib/model-page-pricing'
import type { PricingModel } from '@/features/pricing/types'
import {
  ReferenceTemplatePickerDialog,
  resolveReferenceTemplateMedia,
  type ReferenceTemplatePin,
  type ReferenceTemplateSelection,
  type ReferenceTemplateSlot,
} from '@/features/reference-templates'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { useGeneration } from '../hooks/use-generation'
import { usePlaygroundHistory } from '../hooks/use-playground-history'
import { operationInputGroups, operationInputs } from '../lib/contract-schema'
import {
  intentSuffix,
  needsIntentHint,
  promptHasIntent,
} from '../lib/intent-precheck'
import {
  acceptTypes,
  screenMediaSelection,
  validateOperationMedia,
  type MediaSelectionIssue,
} from '../lib/media-validation'
import { operationsFor } from '../lib/operation-matrix'
import {
  buildOperationSchema,
  buildParamSchema,
  defaultParams,
} from '../lib/param-schema'
import { estimateQuote } from '../lib/quote'
import { toSubmitBody } from '../lib/submit-body'
import { tierGroupForResolution } from '../lib/tier-group'
import { getGenerationTransport } from '../transport'
import type {
  GenerationTask,
  PlaygroundOperation,
  PlaygroundParams,
} from '../types'
import { PlaygroundForm } from './playground-form'
import { PlaygroundHistory } from './playground-history'
import {
  PlaygroundModeSelector,
  type ModePriceLine,
} from './playground-mode-selector'
import { PlaygroundPreview } from './playground-preview'

/**
 * The slot's refusal as one sentence.
 *
 * A helper rather than a nested ternary in the markup: three reasons need three
 * sentences, and the count one needs the model's own documented ceiling.
 */
function selectionIssueMessage(
  issue: MediaSelectionIssue,
  t: TFunction
): string {
  if (issue.code === 'too_many') {
    return t(
      'This model accepts {{count}} reference file(s); the rest were skipped.',
      { count: issue.limit }
    )
  }
  if (issue.code === 'too_large') {
    return t('Each reference file must be under {{size}}MB; it was skipped.', {
      size: Math.round(issue.limitBytes / (1024 * 1024)),
    })
  }
  return t('Unsupported file type {{type}}; it was skipped.', {
    type: issue.mimeType,
  })
}

function mediaUrls(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  return value.filter((item): item is string => typeof item === 'string')
}

export type ModelPlaygroundSectionProps = {
  model: PricingModel
  /** Drives the submit label; unauthenticated users see "登录后生成". */
  authenticated: boolean
  /** Optional: invoked instead of submitting when the visitor is signed out. */
  onRequestSignIn?: () => void
  /** Optional: pre-populated prompt from inspiration community or external link. */
  initialPrompt?: string
  /** Selected group/tier */
  selectedGroup?: string
  /** Configured group ratios */
  groupRatio?: Record<string, number>
}

function formatUsd(usd: number): string {
  if (usd === 0) return '0'
  if (usd < 0.01) return usd.toFixed(4)
  return usd.toFixed(3)
}

function promptOf(params: PlaygroundParams): string {
  return typeof params.prompt === 'string' ? params.prompt : ''
}

const PLAYGROUND_TEMPLATE_SLOTS: readonly ReferenceTemplateSlot[] = [
  'pose',
  'costume',
  'scene',
  'furniture',
  'animal',
  'accessory',
  'style',
  'portrait',
]

export function ModelPlaygroundSection(props: ModelPlaygroundSectionProps) {
  const { t } = useTranslation()
  const transport = getGenerationTransport()
  const modelId = props.model.model_name
  const operations = useMemo(() => operationsFor(props.model), [props.model])

  const [operation, setOperation] = useState<PlaygroundOperation | undefined>(
    () => operations[0]
  )

  const schema = useMemo(
    () =>
      operation
        ? buildOperationSchema(props.model, operation)
        : buildParamSchema(props.model),
    [operation, props.model]
  )

  const [params, setParams] = useState<PlaygroundParams>(() => {
    const initial = defaultParams(schema)
    if (props.initialPrompt) {
      initial.prompt = props.initialPrompt
    }
    return initial
  })
  const [orderedReferenceDraft, setOrderedReferenceDraft] = useState<string[]>(
    []
  )
  const [templateTargetKey, setTemplateTargetKey] = useState<string | null>(
    null
  )
  const selectionScopeRef = useRef<{
    modelId: string
    operation: typeof operation
    params: PlaygroundParams
  } | null>(null)
  useEffect(() => {
    selectionScopeRef.current = { modelId, operation, params }
    return () => {
      selectionScopeRef.current = null
    }
  }, [modelId, operation, params])

  // The mode list belongs to the model, so a model change can invalidate the
  // chosen mode. Fall back to the new model's first mode and rebuild the form.
  // Adjusting during render (rather than in an effect) keeps the stale mode from
  // ever reaching the wire.
  const [lastModelId, setLastModelId] = useState(modelId)
  const droppedModeRef = useRef<PlaygroundOperation | undefined>(undefined)
  if (lastModelId !== modelId) {
    const dropped = operation !== undefined && !operations.includes(operation)
    setLastModelId(modelId)
    setOperation(operations[0])
    setOrderedReferenceDraft([])
    setTemplateTargetKey(null)
    setParams(
      defaultParams(
        operations[0]
          ? buildOperationSchema(props.model, operations[0])
          : buildParamSchema(props.model)
      )
    )
    droppedModeRef.current = dropped ? operation : undefined
  }

  useEffect(() => {
    const dropped = droppedModeRef.current
    if (!dropped) return
    droppedModeRef.current = undefined
    toast.info(t('The previous mode is not available on this model.'))
  }, [modelId, t])

  useEffect(() => {
    const prompt = props.initialPrompt
    if (prompt) {
      setParams((previous) => ({ ...previous, prompt }))
      const el = document.querySelector('#playground')
      if (el) {
        el.scrollIntoView({ behavior: 'smooth' })
      }
    }
  }, [props.initialPrompt])

  const [mode, setMode] = useState<'form' | 'json'>('form')
  const [previewView, setPreviewView] = useState<'preview' | 'json'>('preview')
  const [uploading, setUploading] = useState(false)
  const uploadInFlight = useRef(false)
  const templateMediaByUrl = useRef(
    new Map<string, { pin: ReferenceTemplatePin; sourceUrl: string }>()
  )
  const [selectedTask, setSelectedTask] = useState<GenerationTask | null>(null)
  // The last selection the slot refused, so the reason survives the render that
  // follows a rejected pick.
  const [selectionIssue, setSelectionIssue] =
    useState<MediaSelectionIssue | null>(null)

  /**
   * The token group the request's resolution selects, for a model whose quality
   * tiers are groups. Undefined for every other model, and for a resolution the
   * model's provisioned tiers do not cover — the request then keeps whatever
   * group the page already selected.
   */
  const tierGroup = useMemo(
    () => tierGroupForResolution(props.model, params),
    [params, props.model]
  )

  const activePlaygroundGroup = tierGroup ?? props.selectedGroup

  const currentGroupRatio = useMemo(() => {
    if (!activePlaygroundGroup || !props.groupRatio) return 1
    return getConfiguredGroupRatio(props.groupRatio, activePlaygroundGroup)
  }, [activePlaygroundGroup, props.groupRatio])

  const resolveEstimate = useCallback(
    (next: PlaygroundParams) => {
      const quote = estimateQuote(
        props.model,
        next,
        schema,
        currentGroupRatio,
        activePlaygroundGroup
      )
      return quote ? quote.usd : null
    },
    [activePlaygroundGroup, currentGroupRatio, props.model, schema]
  )

  const generation = useGeneration({ transport, resolveEstimate })
  const history = usePlaygroundHistory(
    transport,
    modelId,
    generation.task,
    props.authenticated
  )

  /**
   * Starting rate for the mode picker.
   *
   * Read from the same catalog ladder the pricing section renders, so the bar
   * can never quote a number the rest of the page does not. It is a starting
   * price, deliberately not the estimate for the configured request: that one
   * belongs to the footer.
   */
  const modePrice = useCallback((): ModePriceLine | null => {
    const groupTiers = activePlaygroundGroup
      ? props.model.billing_quote?.groups?.[activePlaygroundGroup]?.tiers
      : undefined
    const groupUnitPrices = (groupTiers ?? [])
      .map((tier) => Number(tier.unit_usd))
      .filter((value) => Number.isFinite(value) && value > 0)
    if (groupUnitPrices.length > 0) {
      const effectiveUsd = Math.min(...groupUnitPrices)
      const unit =
        schema.modality === 'image' ||
        props.model.billing_quote?.unit === 'count' ||
        props.model.contract?.billing?.unit === 'per_request'
          ? t('per request')
          : t('per second')
      return {
        amount: `${t('from')} ~$${formatUsd(effectiveUsd)} / ${unit}`,
        credits: `${formatCredits(usdToCredits(effectiveUsd))} ${t('credits')}`,
      }
    }
    const entry = priceLadder(props.model, 1).at(0)
    if (!entry) return null
    const effectiveUsd = entry.usd * currentGroupRatio
    const unit =
      schema.modality === 'image' || entry.label === 'per_request'
        ? t('per request')
        : t('per second')
    return {
      amount: `${t('from')} ~$${formatUsd(effectiveUsd)} / ${unit}`,
      credits: `${formatCredits(usdToCredits(effectiveUsd))} ${t('credits')}`,
    }
  }, [
    activePlaygroundGroup,
    currentGroupRatio,
    props.model,
    schema.modality,
    t,
  ])

  const quote = useMemo(
    () =>
      estimateQuote(
        props.model,
        params,
        schema,
        currentGroupRatio,
        activePlaygroundGroup
      ),
    [activePlaygroundGroup, currentGroupRatio, params, props.model, schema]
  )

  // Resolved at paint time so the message follows a language switch. The server
  // reason is preferred; the fallback only covers a failure that carries none.
  const submitError = generation.error
    ? getServerErrorMessage(
        generation.error,
        t('Generation failed. Please try again.')
      )
    : null

  const onParamChange = useCallback(
    (key: string, value: string | number | boolean) => {
      setParams((previous) => ({ ...previous, [key]: value }))
    },
    []
  )

  const onMediaFiles = useCallback(
    (key: string, files: FileList | null, replaceIndex?: number) => {
      if (!files?.length || uploadInFlight.current) return
      const control = schema.controls.find((entry) => entry.key === key)
      const existing = mediaUrls(params[key])
      const replaced =
        replaceIndex === undefined ? undefined : existing[replaceIndex]
      if (replaceIndex !== undefined && !replaced) return
      // The slot refuses what the model cannot take before anything is
      // uploaded: the gateway precharges, so a rejected file must never leave
      // the browser.
      const { accepted, issue } = screenMediaSelection(
        {
          accept: acceptTypes(control?.accept),
          maxCount: control?.maxCount,
          maxBytes: control?.maxBytes,
        },
        existing.length - (replaced ? 1 : 0),
        replaced ? [files[0]] : [...files]
      )
      setSelectionIssue(issue)
      if (accepted.length === 0) return

      uploadInFlight.current = true
      setUploading(true)
      void Promise.all(
        accepted.map((file) =>
          transport.uploadReference(file).then((result) => result.url)
        )
      )
        .then((urls) => {
          setParams((previous) => {
            const current = mediaUrls(previous[key])
            if (replaceIndex !== undefined) {
              if (current[replaceIndex] !== replaced) return previous
              return {
                ...previous,
                [key]: current.map((url, index) =>
                  index === replaceIndex ? urls[0] : url
                ),
              }
            }
            const cap = control?.maxCount
            const incoming =
              cap === undefined
                ? urls
                : urls.slice(0, Math.max(0, cap - current.length))
            return { ...previous, [key]: [...current, ...incoming] }
          })
        })
        .catch((error: unknown) => {
          toast.error(getServerErrorMessage(error, t('Upload failed')))
        })
        .finally(() => {
          uploadInFlight.current = false
          setUploading(false)
        })
    },
    [params, schema, t, transport]
  )

  const onMediaRemove = useCallback((key: string, index: number) => {
    setSelectionIssue(null)
    setParams((previous) => {
      const current = previous[key]
      if (!Array.isArray(current)) return previous
      const urls = mediaUrls(current)
      return {
        ...previous,
        [key]: urls.filter((_, position) => position !== index),
      }
    })
  }, [])

  const onMediaSwap = useCallback((key: string, index = 1) => {
    setParams((previous) => {
      const urls = mediaUrls(previous[key])
      if (index < 1 || index >= urls.length) return previous
      const first = urls[0]
      urls[0] = urls[index]
      urls[index] = first
      return { ...previous, [key]: urls }
    })
  }, [])

  const orderedReferenceControl = schema.controls.find(
    (control) => control.firstItemRole === 'first_frame'
  )
  const orderedImageReferences = operationInputs(
    props.model.contract,
    'video_multi_ref'
  ).some((input) => input.firstItemRole === 'first_frame')

  /** Only ordered images and a single first frame share a starting image. */
  const onOperationChange = useCallback(
    (next: PlaygroundOperation) => {
      if (next === operation || uploadInFlight.current) return
      const nextSchema = buildOperationSchema(props.model, next)
      const rebuilt = defaultParams(nextSchema)
      const prompt = promptOf(params)
      if (
        prompt &&
        nextSchema.controls.some((control) => control.key === 'prompt')
      ) {
        rebuilt.prompt = prompt
      }

      const nextOrderedReference = nextSchema.controls.find(
        (control) => control.firstItemRole === 'first_frame'
      )
      if (
        operation === 'video_multi_ref' &&
        orderedReferenceControl &&
        next === 'first_frame' &&
        nextSchema.controls.some(
          (control) => control.mediaRole === 'first_frame'
        )
      ) {
        const urls = mediaUrls(params[orderedReferenceControl.key])
        setOrderedReferenceDraft(urls)
        rebuilt.first_frame = urls.slice(0, 1)
      } else if (
        operation === 'first_frame' &&
        next === 'video_multi_ref' &&
        nextOrderedReference
      ) {
        const start = mediaUrls(params.first_frame)[0]
        const previousPosition = orderedReferenceDraft.indexOf(start)
        const ordered = orderedReferenceDraft.slice(1)
        if (previousPosition > 0) {
          ordered[previousPosition - 1] = orderedReferenceDraft[0]
        }
        rebuilt[nextOrderedReference.key] = start
          ? [start, ...ordered]
          : ordered
        setOrderedReferenceDraft([])
      } else {
        setOrderedReferenceDraft([])
      }

      setSelectionIssue(null)
      setTemplateTargetKey(null)
      setOperation(next)
      setParams(rebuilt)
      setSelectedTask(null)
      generation.reset()
    },
    [
      generation,
      operation,
      orderedReferenceControl,
      orderedReferenceDraft,
      params,
      props.model,
    ]
  )

  const templateImageInput = useCallback(
    async (sourceUrl: string, id: string) => {
      if (!sourceUrl.startsWith('/')) return sourceUrl
      if (!props.authenticated) {
        return new URL(sourceUrl, window.location.origin).toString()
      }
      const response = await fetch(sourceUrl)
      if (!response.ok) throw new Error(t('Upload failed'))
      const blob = await response.blob()
      const mime = blob.type || 'image/webp'
      const extByMime: Record<string, string> = {
        'image/png': 'png',
        'image/jpeg': 'jpg',
      }
      const file = new File([blob], `${id}.${extByMime[mime] ?? 'webp'}`, {
        type: mime,
      })
      const uploaded = await transport.uploadReference(file)
      return uploaded.url
    },
    [props.authenticated, t, transport]
  )

  const onMediaTemplateSelect = useCallback(
    async (key: string, selection: ReferenceTemplateSelection) => {
      if (uploadInFlight.current) return
      const scope = { modelId, operation }
      const control = schema.controls.find((item) => item.key === key)
      const maxCount = control?.maxCount
      const replaceFirst = operation === 'first_frame' && orderedImageReferences
      const pin = {
        asset_id: selection.id,
        revision: selection.revision,
        variant: selection.variant,
        usage: selection.slot,
      }
      let sourceUrl: string
      let resolvedUrl: string
      uploadInFlight.current = true
      setUploading(true)
      try {
        const [asset] = await resolveReferenceTemplateMedia([pin])
        if (
          selectionScopeRef.current?.modelId !== scope.modelId ||
          selectionScopeRef.current.operation !== scope.operation
        ) {
          return
        }
        sourceUrl = asset.url
        resolvedUrl = await templateImageInput(sourceUrl, selection.id)
      } catch (error) {
        if (
          selectionScopeRef.current?.modelId === scope.modelId &&
          selectionScopeRef.current.operation === scope.operation
        ) {
          toast.error(
            getServerErrorMessage(
              error,
              t('Failed to load reference templates')
            )
          )
        }
        return
      } finally {
        uploadInFlight.current = false
        setUploading(false)
      }

      if (
        selectionScopeRef.current?.modelId !== scope.modelId ||
        selectionScopeRef.current.operation !== scope.operation
      ) {
        return
      }

      templateMediaByUrl.current.set(resolvedUrl, { pin, sourceUrl })
      setSelectionIssue(null)
      setParams((previous) => {
        const urls = mediaUrls(previous[key])
        if (replaceFirst) {
          return { ...previous, [key]: [resolvedUrl] }
        }
        if (maxCount !== undefined && urls.length >= maxCount) return previous
        if (urls.includes(resolvedUrl)) return previous
        return { ...previous, [key]: [...urls, resolvedUrl] }
      })
    },
    [
      modelId,
      operation,
      orderedImageReferences,
      schema.controls,
      t,
      templateImageInput,
    ]
  )

  const reset = useCallback(() => {
    if (uploadInFlight.current) return
    setSelectionIssue(null)
    setOrderedReferenceDraft([])
    setTemplateTargetKey(null)
    templateMediaByUrl.current.clear()
    setParams(defaultParams(schema))
    setSelectedTask(null)
    generation.reset()
  }, [generation, schema])

  // The model's declared inputs, checked here so a missing or over-full set is
  // refused by the form instead of by the gateway after submission.
  const mediaIssue = operation
    ? validateOperationMedia(
        operationInputs(props.model.contract, operation),
        params,
        operation,
        operationInputGroups(props.model.contract, operation)
      )
    : null

  const intentMissing =
    operation !== undefined &&
    needsIntentHint(operation) &&
    !promptHasIntent(operation, promptOf(params))

  const completePrompt = useCallback(() => {
    if (!operation) return
    const suffix = intentSuffix(operation)
    if (!suffix) return
    setParams((previous) => {
      const prompt = promptOf(previous)
      if (prompt.startsWith(suffix)) return previous
      return { ...previous, prompt: `${suffix}${prompt}` }
    })
  }, [operation])

  const buildBody = useCallback(
    (inputs = params) => {
      const body = toSubmitBody(modelId, operation, schema, inputs)
      // A resolved tier group travels as `X-Omnimux-Group`, so the body never
      // carries a second group that could disagree with the resolution.
      if (
        !tierGroup &&
        props.selectedGroup &&
        props.selectedGroup !== 'default'
      ) {
        body.group = props.selectedGroup
      }
      return body
    },
    [modelId, operation, params, props.selectedGroup, schema, tierGroup]
  )

  const submit = useCallback(async () => {
    if (uploadInFlight.current || generation.submitting) return
    if (!props.authenticated) {
      props.onRequestSignIn?.()
      return
    }
    let inputs = params
    const controls = schema.controls.filter(
      (control) => control.kind === 'media'
    )
    const urls = [
      ...new Set(controls.flatMap((control) => mediaUrls(params[control.key]))),
    ]
    const templates = urls.flatMap((url) => {
      const reference = templateMediaByUrl.current.get(url)
      return reference ? [{ url, ...reference }] : []
    })
    if (templates.length > 0) {
      uploadInFlight.current = true
      setUploading(true)
      try {
        const resolved = await resolveReferenceTemplateMedia(
          templates.map((entry) => entry.pin)
        )
        const mediaUrlsByInput = new Map<string, string>()
        for (const [index, asset] of resolved.entries()) {
          const entry = templates[index]
          if (entry.sourceUrl !== asset.url) {
            mediaUrlsByInput.set(
              entry.url,
              await templateImageInput(asset.url, entry.pin.asset_id)
            )
          }
        }
        if (mediaUrlsByInput.size > 0) {
          inputs = { ...params }
          for (const control of controls) {
            inputs[control.key] = mediaUrls(params[control.key]).map(
              (url) => mediaUrlsByInput.get(url) ?? url
            )
          }
        }
      } catch (error) {
        toast.error(
          getServerErrorMessage(error, t('Failed to load reference templates'))
        )
        return
      } finally {
        uploadInFlight.current = false
        setUploading(false)
      }
      if (
        selectionScopeRef.current?.modelId !== modelId ||
        selectionScopeRef.current.operation !== operation ||
        selectionScopeRef.current.params !== params
      ) {
        return
      }
    }
    setSelectedTask(null)
    const body = buildBody(inputs)
    const targetModel =
      typeof body.model === 'string' && body.model ? body.model : modelId
    void generation.submit(targetModel, body, schema.modality, tierGroup)
  }, [
    buildBody,
    generation,
    modelId,
    operation,
    params,
    props,
    schema,
    t,
    templateImageInput,
    tierGroup,
  ])

  const onSelectHistoryTask = useCallback((task: GenerationTask) => {
    setSelectedTask(task)
    setPreviewView('preview')
  }, [])

  // When no task is currently running and user hasn't explicitly selected one,
  // default to previewing the latest completed task with media from history.
  const latestCompletedHistoryTask = useMemo(() => {
    if (!history.tasks || history.tasks.length === 0) return null
    return (
      history.tasks.find(
        (t) =>
          t.status === 'succeeded' &&
          Array.isArray(t.media) &&
          t.media.length > 0
      ) ??
      history.tasks[0] ??
      null
    )
  }, [history.tasks])

  const activeTask =
    generation.task ?? selectedTask ?? latestCompletedHistoryTask

  const jsonText = useMemo(() => {
    const body = buildBody()
    const displayModel =
      typeof body.model === 'string' && body.model ? body.model : modelId
    return JSON.stringify({ model: displayModel, ...body }, null, 2)
  }, [buildBody, modelId])

  const applyJson = useCallback(
    (text: string) => {
      try {
        const parsed = JSON.parse(text) as Record<string, unknown>
        setParams((previous) => {
          const next = { ...previous }
          for (const [key, value] of Object.entries(parsed)) {
            if (key === 'model' || key === 'operation') continue
            if (orderedReferenceControl && key === 'image_urls') {
              next[orderedReferenceControl.key] = mediaUrls(value)
              delete next.image_urls
              continue
            }
            if (
              typeof value === 'string' ||
              typeof value === 'number' ||
              typeof value === 'boolean' ||
              Array.isArray(value)
            ) {
              next[key] = value as string | number | boolean | string[]
            }
          }
          return next
        })
      } catch {
        // A partially typed document must not clobber the form parameters.
      }
    },
    [orderedReferenceControl]
  )

  let submitLabel = t('Sign in to generate')
  if (props.authenticated) {
    submitLabel = generation.submitting ? t('Generating…') : t('Generate')
  }

  const blockedId = useId()
  const blockedFeedback = useMemo(() => {
    if (!mediaIssue) return null
    if (mediaIssue.code === 'audio_alone') {
      return {
        message: t(
          'Reference audio needs at least one reference image or video.'
        ),
        inline: true,
      }
    }
    const control = schema.controls.find(
      (item) => item.key === mediaIssue.slotKey
    )
    if (control?.firstItemRole) {
      const message =
        mediaIssue.code === 'too_many'
          ? t('Choose at most {{count}} reference images', {
              count: mediaIssue.max,
            })
          : t('Add two reference images')
      return { message, inline: (control.maxCount ?? 0) <= 2 }
    }
    return {
      message: t('Add the required input: {{slot}}', {
        slot: t(control?.labelKey ?? 'Input'),
      }),
      inline: true,
    }
  }, [mediaIssue, schema, t])

  return (
    <section id='playground' className='scroll-mt-[176px] space-y-6'>
      {/* Lead-in spans the full content width, as on the benchmark page. */}
      <div className='space-y-2'>
        <h2
          data-parity='playground.intro.title'
          className='text-[32px] leading-[1.25] font-bold tracking-[-0.02em]'
        >
          {t('Before integrating the API, try {{name}} first.', {
            name: props.model.model_name,
          })}
        </h2>
        <p
          data-parity='playground.intro.desc'
          className='text-muted-foreground text-sm leading-[1.7]'
        >
          {t(
            'Test {{name}} output quality, estimate credit usage, and generate one sample before going to production.',
            { name: props.model.model_name }
          )}
        </p>
      </div>

      {/*
        Benchmark proportions: a narrow fixed form column beside a much wider
        preview/history column (measured 428px vs 766px inside a 1216px content
        width), not an even split.
      */}
      <div className='grid gap-5 lg:grid-cols-[428px_minmax(0,1fr)]'>
        <div className='space-y-3'>
          {/*
            The mode picker leads the column. The lead-in above the grid already
            states what the panel is for, so a repeated title plus helper line
            only pushed the controls down.
          */}
          <div className='space-y-4 rounded-(--radius-media) border p-4'>
            {operations.length > 0 && (
              <PlaygroundModeSelector
                operations={operations}
                value={operation ?? operations[0]}
                disabled={generation.submitting || uploading}
                orderedImageReferences={orderedImageReferences}
                priceFor={modePrice}
                onChange={onOperationChange}
              />
            )}

            <ToggleGroup
              data-parity='playground.mode.switch'
              value={[mode]}
              onValueChange={(values) => {
                const next = values.at(0)
                if (next === 'form' || next === 'json') setMode(next)
              }}
              variant='outline'
              size='sm'
              className='bg-muted/40 w-fit rounded-lg border p-0.5'
              aria-label={t('Input mode')}
            >
              <ToggleGroupItem value='form'>{t('Form mode')}</ToggleGroupItem>
              <ToggleGroupItem value='json'>{t('JSON mode')}</ToggleGroupItem>
            </ToggleGroup>

            {mode === 'form' ? (
              <PlaygroundForm
                schema={schema}
                params={params}
                uploading={uploading}
                disabled={generation.submitting}
                replaceSingleFirstFrame={
                  operation === 'first_frame' && orderedImageReferences
                }
                onParamChange={onParamChange}
                onMediaFiles={onMediaFiles}
                onMediaRemove={onMediaRemove}
                onMediaSwap={onMediaSwap}
                onOpenTemplatePicker={(key) => setTemplateTargetKey(key)}
              />
            ) : (
              <Textarea
                value={jsonText}
                rows={18}
                spellCheck={false}
                className='font-mono text-[12px]'
                aria-label={t('Request JSON')}
                disabled={uploading}
                onChange={(event) => applyJson(event.target.value)}
              />
            )}

            {blockedFeedback && (
              <p
                id={blockedId}
                data-parity='playground.form.blocked'
                role='status'
                className={
                  blockedFeedback.inline
                    ? 'text-muted-foreground text-[12px] leading-5'
                    : 'sr-only'
                }
              >
                {blockedFeedback.message}
              </p>
            )}

            {selectionIssue && (
              <p
                data-parity='playground.form.selection-issue'
                role='alert'
                className='text-muted-foreground text-[12px] leading-5'
              >
                {selectionIssueMessage(selectionIssue, t)}
              </p>
            )}

            {intentMissing && (
              <div
                data-parity='playground.form.intent-hint'
                role='status'
                className='flex flex-wrap items-center gap-2'
              >
                <p className='text-muted-foreground text-[12px] leading-5'>
                  {t(
                    'This prompt does not state what to edit or how to continue, so the model may reject the task after it is queued.'
                  )}
                </p>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  className='h-7 rounded-full px-3 text-[12px]'
                  onClick={completePrompt}
                >
                  {t('Complete the prompt')}
                </Button>
              </div>
            )}

            {/*
              Benchmark behaviour: Reset and submit stick to the bottom of the
              viewport while the parameters scroll, so the primary action stays
              reachable. It sits last in the card so it never covers a field.
            */}
            <div className='bg-background/95 sticky bottom-0 z-10 -mx-4 -mb-4 flex flex-wrap items-center justify-between gap-2.5 rounded-b-(--radius-media) border-t px-4 pt-3 pb-4 backdrop-blur'>
              {submitError ? (
                <p
                  data-parity='playground.footer.error'
                  role='alert'
                  className='text-destructive basis-full text-[13px] leading-5'
                >
                  {submitError}
                </p>
              ) : null}
              <p
                data-parity='playground.footer.quote'
                className='text-[13px] tabular-nums'
              >
                {quote
                  ? `${t('Estimate')}: ~$${formatUsd(quote.usd)} · ${formatCredits(quote.credits)} ${t('credits')}`
                  : `${t('Estimate')}: —`}
              </p>
              <div className='flex items-center gap-2'>
                <Button
                  data-parity='playground.footer.reset'
                  variant='outline'
                  className='h-9 rounded-full px-4 text-[13px] font-medium'
                  disabled={uploading}
                  onClick={reset}
                >
                  {t('Reset')}
                </Button>
                <Button
                  data-parity='playground.footer.submit'
                  className='bg-foreground text-background hover:bg-foreground/90 h-10 rounded-full px-[22px] text-sm font-semibold'
                  disabled={
                    generation.submitting || uploading || mediaIssue !== null
                  }
                  title={
                    blockedFeedback?.inline === false
                      ? blockedFeedback.message
                      : undefined
                  }
                  aria-describedby={
                    blockedFeedback?.inline === false ? blockedId : undefined
                  }
                  onClick={submit}
                >
                  {submitLabel}
                </Button>
              </div>
            </div>
          </div>
        </div>

        <div className='space-y-6'>
          <PlaygroundPreview
            task={activeTask}
            draftJson={jsonText}
            view={previewView}
            onViewChange={setPreviewView}
          />
          <PlaygroundHistory
            tasks={history.tasks}
            loading={history.loading}
            selectedTaskId={activeTask?.taskId ?? null}
            onSelectTask={onSelectHistoryTask}
          />
        </div>
      </div>
      <ReferenceTemplatePickerDialog
        open={templateTargetKey !== null}
        onOpenChange={(open) => {
          if (!open) setTemplateTargetKey(null)
        }}
        slot={PLAYGROUND_TEMPLATE_SLOTS[0]}
        slots={PLAYGROUND_TEMPLATE_SLOTS}
        selectedUrls={
          templateTargetKey ? mediaUrls(params[templateTargetKey]) : undefined
        }
        onSelect={(selection) => {
          if (!templateTargetKey) return
          void onMediaTemplateSelect(templateTargetKey, selection)
        }}
      />
    </section>
  )
}
