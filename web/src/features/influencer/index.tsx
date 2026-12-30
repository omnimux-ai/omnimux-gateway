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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearch } from '@tanstack/react-router'
import { Plus, Compass, History } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { useReferenceTemplateCatalog } from '@/features/reference-templates'
import { setPublicAnalyticsIds } from '@/lib/analytics-public-ids'
import { getDesktopEmbedBridge } from '@/lib/desktop-embed'
import { ROLE } from '@/lib/roles'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import './influencer.css'
import {
  deletePublishedPreset,
  fetchInfluencerOptions,
  fetchInfluencerTasks,
  fetchExploreCatalog,
  fetchExploreFeed,
  fetchPricing,
  fetchPublishedPresets,
  fetchTaxonomy,
  fetchStylingQuickPicks,
  fetchUserGroups,
  publishInfluencerPreset,
  type MultiViewSubmitBody,
} from './api'
import { BuilderPanel } from './components/builder-panel'
import { BuilderReferencePicker } from './components/builder-reference-picker'
import { CharacterModeSwitch } from './components/character-mode-switch'
import { CharacterPickerPanel } from './components/character-picker-panel'
import { ExploreHero } from './components/explore-hero'
import { ExploreMotionGrid } from './components/explore-motion-grid'
import { ExplorePresetGrid } from './components/explore-preset-grid'
import { ExploreSkeleton } from './components/explore-skeleton'
import { ExploreStylingGrid } from './components/explore-styling-grid'
import { ExploreTabs } from './components/explore-tabs'
import { FeedGrid } from './components/feed-grid'
import { GenerateBar } from './components/generate-bar'
import { HistoryPreviewDialog } from './components/history-preview-dialog'
import { LoginGateDialog } from './components/login-gate-dialog'
import { MediaSlot } from './components/media-slot'
import { MotionPanel } from './components/motion-panel'
import { MotionPresetDialog } from './components/motion-preset-dialog'
import { MultiViewDialog } from './components/multi-view-dialog'
import { PresetPreviewDialog } from './components/preset-preview-dialog'
import { PublishPresetDialog } from './components/publish-preset-dialog'
import { CharacterSettingsSummary } from './components/settings-summary'
import { SourceTabs } from './components/source-tabs'
import { StylingPanel } from './components/styling-panel'
import {
  StylingReferencePicker,
  type StylingPickerTarget,
} from './components/styling-reference-picker'
import { StylingSettingsSummary } from './components/styling-settings-summary'
import { SubscribePaywall } from './components/subscribe-paywall'
import { UpscalePanel } from './components/upscale-panel'
import { VideoPickerPanel } from './components/video-picker-panel'
import { WorkbenchModeTabs } from './components/workbench-mode-tabs'
import { useBuilder } from './hooks/use-builder'
import { useCharacterUploads } from './hooks/use-character-uploads'
import { useGenerationQueueNotice } from './hooks/use-generation-queue-notice'
import { useLoginGate } from './hooks/use-login-gate'
import {
  MOTION_MAX_IMAGES,
  RECREATE_MAX_IMAGES,
  useMotion,
} from './hooks/use-motion'
import { useMultiViewSubmit } from './hooks/use-multiview'
import { usePaywallRecovery } from './hooks/use-paywall-recovery'
import { usePreviewStack } from './hooks/use-preview-stack'
import { useStyling } from './hooks/use-styling'
import {
  useInfluencerHistory,
  useMotionSubmit,
  useSheetSubmit,
  useStylingSubmit,
  useUpscaleSubmit,
} from './hooks/use-tasks'
import { useToolHandoff } from './hooks/use-tool-handoff'
import { useUploadLibrary } from './hooks/use-upload-library'
import {
  imageUpscaleAccept,
  useUpscale,
  videoUpscaleAccept,
} from './hooks/use-upscale'
import { normalizeSelection } from './lib/builder-draft'
import { imageModels, quoteCredits, resolveImageRoute } from './lib/catalog'
import { submitFailureText, toastInfluencerError } from './lib/error-copy'
import { readExploreTab, writeExploreTab } from './lib/explore-tab'
import { sheetSubmitBody, type SubmitSheet } from './lib/generation-recovery'
import { takeGuestDraft } from './lib/guest'
import { hiddenTaskIds, hideTask } from './lib/hidden'
import {
  isSuccessStatus,
  isVideoTask,
  parentTaskId,
  parseStylingMeta,
  parseTaskMeta,
  taskAbsoluteImageUrl,
  resolveTaskCharacterSource,
  taskImageUrl,
  taskKind,
  taskVideoUrl,
} from './lib/history'
import type { PaywallOrigin } from './lib/insufficient-credits'
import {
  readPresetsCache,
  readTaxonomyCache,
  writePresetsCache,
  writeTaxonomyCache,
} from './lib/library-cache'
import {
  communityTrendPresets,
  motionExplorePresets,
  motionPresetApplyBlockedKey,
} from './lib/motion-explore'
import {
  canDeriveMultiView,
  hasActiveMultiViewChild,
  latestMultiViewChild,
  MULTIVIEW_SIZE,
  partitionTasks,
  taskKey,
} from './lib/multiview'
import {
  hasOptionsVideoResolution,
  quoteOptionsVideoCredits,
  resolveOptionsImageRoute,
  resolveOptionsStylingRoute,
} from './lib/options-quote'
import {
  applyPresetSelection,
  publishedPresets,
  usablePresets,
} from './lib/presets'
import { rollableCount } from './lib/randomize'
import { referenceVideoCandidate } from './lib/reference-candidates'
import { readSource, writeSource } from './lib/source'
import {
  MAX_STYLING_SUBJECTS,
  resolveQuickPickTitle,
  resolveStylingRoute,
} from './lib/styling'
import {
  buildMotionSubmitPayload,
  parseStoredMotionPayload,
} from './lib/submit-payload'
import {
  conflictMessage,
  isAnimalTier,
  isCharacterTier,
  totalSelected,
  type RemovedPick,
} from './lib/taxonomy'
import { INFLUENCER_ANALYTICS_EVENTS, trackInfluencerEvent } from './lib/track'
import {
  quoteImageUpscaleCredits,
  quoteVideoUpscaleCredits,
} from './lib/upscale-quote'
import { quoteVideoCredits } from './lib/video-quote'
import { readWorkbenchMode, writeWorkbenchMode } from './lib/workbench-mode'
import type {
  ExplorePreset,
  ImageSubMode,
  InfluencerExploreTab,
  InfluencerSource,
  MotionExplorePreset,
  StylingPreset,
  TaskRecord,
  WorkbenchMode,
} from './types'

function resolveAbsoluteHttpMediaUrl(rawUrl: string | null): string | null {
  if (!rawUrl) return null
  try {
    const base =
      typeof window !== 'undefined' && window.location?.origin
        ? window.location.origin
        : 'https://omnimux.ai'
    const resolved = new URL(rawUrl, base)
    if (resolved.protocol !== 'http:' && resolved.protocol !== 'https:') {
      return null
    }
    return resolved.href
  } catch {
    return null
  }
}

export function InfluencerWorkbench() {
  const { t, i18n } = useTranslation()
  const search = useSearch({ strict: false }) as { recreate?: string }
  const queryClient = useQueryClient()
  // 灵感库的发布/下架是管理员特权；未登录或资料未就绪时按普通用户处理。
  const role = useAuthStore((s) => s.auth.user?.role ?? 0)
  const isAdmin = role >= ROLE.ADMIN
  const loginGate = useLoginGate()
  const { isGuest, requireLogin } = loginGate

  // 工作台的两个面：角色设计与动态视频。各自的历史记录分开列出，
  // 视频面的生成键提交视频任务。
  const [workbenchMode, setWorkbenchMode] = useState<WorkbenchMode>(() =>
    readWorkbenchMode()
  )
  const [imageSubMode, setImageSubMode] = useState<ImageSubMode>('design')
  const [stylingPickerTarget, setStylingPickerTarget] =
    useState<StylingPickerTarget | null>(null)
  const stylingPickerTargetRef = useRef<StylingPickerTarget | null>(null)
  const motion = useMotion()
  const accountId = useAuthStore((state) => state.auth.user?.id)
  const upscale = useUpscale({ isGuest, authUserId: accountId })
  const resetMotion = motion.reset
  const resetUpscale = upscale.resetForAccountSwitch

  const closeVideoPicker = motion.closeVideoPicker
  const closeCharacterPicker = motion.closeCharacterPicker
  const closeUpscalePickers = upscale.closePickers
  const onWorkbenchModeChange = useCallback(
    (next: WorkbenchMode) => {
      closeVideoPicker()
      closeCharacterPicker()
      closeUpscalePickers()
      setStylingPickerTarget(null)
      setWorkbenchMode(next)
      writeWorkbenchMode(next)
    },
    [closeVideoPicker, closeCharacterPicker, closeUpscalePickers]
  )

  const toolHandoff = useToolHandoff({
    isGuest,
    workbenchMode,
    onWorkbenchModeChange,
    motionMode: motion.mode,
    setMotionMode: motion.setMode,
    setRemoteVideo: motion.setRemoteVideo,
  })

  const cachedTaxonomy = useMemo(() => readTaxonomyCache(), [])
  const cachedPresets = useMemo(() => readPresetsCache(), [])

  const taxonomyQ = useQuery({
    queryKey: ['influencer', 'taxonomy'],
    queryFn: fetchTaxonomy,
    initialData: cachedTaxonomy ?? undefined,
    initialDataUpdatedAt: 0,
  })
  const stylingQuickPicksQ = useQuery({
    queryKey: ['influencer', 'styling-quick-picks', 'web', accountId ?? 'guest'],
    queryFn: ({ signal }) => fetchStylingQuickPicks('web', signal),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  const pricingQ = useQuery({
    queryKey: ['influencer', 'pricing', accountId],
    queryFn: fetchPricing,
  })
  const groupsQ = useQuery({
    queryKey: ['influencer', 'groups', accountId],
    queryFn: fetchUserGroups,
    enabled: !isGuest,
  })
  const optionsQ = useQuery({
    queryKey: ['influencer', 'options', 'web', accountId],
    queryFn: () => fetchInfluencerOptions(),
    enabled: !isGuest,
  })
  const presetsQ = useQuery({
    queryKey: ['influencer', 'presets'],
    queryFn: fetchPublishedPresets,
    initialData: cachedPresets ?? undefined,
    initialDataUpdatedAt: 0,
    staleTime: 5 * 60 * 1000,
  })
  // 历史记录聚合显示：图片与视频任务不分页签，统一按时间排序混排。
  const historyQ = useInfluencerHistory(!isGuest)
  const desktopBridge = getDesktopEmbedBridge()

  useEffect(() => {
    if (!desktopBridge) return
    return desktopBridge.onTaskEvent((event) => {
      if (event.type === 'task-created' || event.type === 'task-updated') {
        void queryClient.invalidateQueries({
          queryKey: ['influencer', 'history', 'pages'],
        })
      }
    })
  }, [desktopBridge, queryClient])

  const onSaveToDesktopAssets = useCallback(
    async (task: TaskRecord) => {
      const bridge = getDesktopEmbedBridge()
      if (!bridge) return
      const kind = taskKind(task)
      if (kind !== 'sheet' && kind !== 'multiview' && kind !== 'styling') {
        return
      }
      const imageUrl = resolveAbsoluteHttpMediaUrl(taskImageUrl(task))
      if (!imageUrl) {
        toast.error(t('The character image is no longer available.'))
        return
      }
      try {
        const res = await bridge.saveToDesktopAssets({
          taskId: taskKey(task),
          kind,
          imageUrl,
        })
        if (res?.ok) {
          toast.success(t('Saved to desktop asset library'))
        } else {
          toast.error(res?.error || t('Request failed'))
        }
      } catch (err) {
        toast.error(err instanceof Error ? err.message : t('Request failed'))
      }
    },
    [t]
  )

  const onSendToChat = useCallback(
    async (task: TaskRecord) => {
      const bridge = getDesktopEmbedBridge()
      if (!bridge) return
      const video = isVideoTask(task)
      const mediaUrl = resolveAbsoluteHttpMediaUrl(
        video ? taskVideoUrl(task) : taskImageUrl(task)
      )
      if (!mediaUrl) {
        toast.error(t('Media is no longer available'))
        return
      }
      try {
        const res = await bridge.sendToChat({
          kind: video ? 'video' : 'image',
          url: mediaUrl,
          taskId: taskKey(task),
        })
        if (res?.ok) {
          toast.success(t('Added to chat'))
        } else {
          toast.error(res?.error || t('Request failed'))
        }
      } catch (err) {
        toast.error(err instanceof Error ? err.message : t('Request failed'))
      }
    },
    [t]
  )
  // Keep all observed children for the submission guard, including off-page parents.
  const storedBoards = useMemo(() => {
    const byParent = new Map<string, TaskRecord[]>()
    for (const task of historyQ.items) {
      const parent = parentTaskId(task)
      if (!parent) continue
      const children = byParent.get(parent)
      if (children) children.push(task)
      else byParent.set(parent, [task])
    }
    return byParent
  }, [historyQ.items])
  // Both pickers read this one merged page set. A motion-only query here used
  // to stay cold until the video panel opened, so the first open waited for a
  // list request; loading more may also fetch an image page, which is cheap
  // compared with a second polling query.

  const taxonomyData = taxonomyQ.data
  const fetchedTaxonomyAfterMount = taxonomyQ.isFetchedAfterMount
  useEffect(() => {
    if (!fetchedTaxonomyAfterMount || !taxonomyData) return
    writeTaxonomyCache(taxonomyData)
  }, [fetchedTaxonomyAfterMount, taxonomyData])

  const presetsData = presetsQ.data
  const fetchedPresetsAfterMount = presetsQ.isFetchedAfterMount
  useEffect(() => {
    if (!fetchedPresetsAfterMount || !presetsData) return
    writePresetsCache(presetsData)
  }, [fetchedPresetsAfterMount, presetsData])

  const taxonomy = taxonomyQ.data?.taxonomy ?? null
  const stylingTaxonomy = taxonomyQ.data?.styling
  const builder = useBuilder(taxonomy)
  const uiLang = i18n.resolvedLanguage || i18n.language || 'en'
  const resolvePickTitle = useCallback(
    (pick: Parameters<typeof resolveQuickPickTitle>[0]) =>
      resolveQuickPickTitle(pick, t, uiLang),
    [t, uiLang]
  )
  const styling = useStyling(
    stylingTaxonomy,
    stylingQuickPicksQ.data?.slots,
    resolvePickTitle
  )
  const resetBuilder = builder.reset
  const setImageModel = builder.setModel
  const currentImageModel = builder.state.model
  // Restore the look a visitor assembled on the landing page or before
  // signing in — consumed once, for guests and signed-in users alike.
  const draftRestored = useRef(false)
  useEffect(() => {
    if (draftRestored.current || !taxonomy) return
    draftRestored.current = true
    const draft = takeGuestDraft()
    if (!draft) return
    const draftTier = draft.tier
    builder.applyLook({
      tier: draftTier,
      values: normalizeSelection(taxonomy, draftTier, draft.selection),
      locks: draft.locks,
      image_url: draft.imageUrl,
      image_mime_type: draft.imageMimeType,
      model: draft.model || undefined,
      group: draft.group || undefined,
    })
    if (draft.vendorId != null) builder.setVendorId(draft.vendorId)
    // A visitor who arrived through the landing's photo entry was promised the
    // photo slot, which lives on the video face.
    if (draft.mode && draft.mode !== workbenchMode) {
      onWorkbenchModeChange(draft.mode)
    }
    builder.setSeed(draft.seed)
  }, [isGuest, taxonomy, builder, workbenchMode, onWorkbenchModeChange])

  // Funnel start: separate guest landings from signed-in visits.
  const pageViewed = useRef(false)
  useEffect(() => {
    if (pageViewed.current) return
    pageViewed.current = true
    trackInfluencerEvent(INFLUENCER_ANALYTICS_EVENTS.PAGE_VIEW, {
      guest: isGuest,
    })
  }, [isGuest])
  const sheetSubmit = useSheetSubmit()
  const { submitting, submit } = sheetSubmit
  const stylingSubmit = useStylingSubmit()
  const motionSubmit = useMotionSubmit()
  const upscaleSubmit = useUpscaleSubmit()
  const multiView = useMultiViewSubmit()
  const submissionBusy =
    submitting ||
    stylingSubmit.submitting ||
    motionSubmit.submitting ||
    upscaleSubmit.submitting ||
    multiView.submittingParent !== null
  const generationBusy =
    submissionBusy ||
    motion.characterUploading ||
    motion.videoMetadataLoading ||
    motion.videoPreparing ||
    upscale.imageUploading ||
    upscale.videoUploading
  const pending = useMemo(
    () => [
      ...sheetSubmit.tasks,
      ...stylingSubmit.tasks,
      ...motionSubmit.tasks,
      ...upscaleSubmit.tasks,
    ],
    [
      sheetSubmit.tasks,
      stylingSubmit.tasks,
      motionSubmit.tasks,
      upscaleSubmit.tasks,
    ]
  )
  const submittedGenerations = useMemo(
    () => [...pending, ...Object.values(multiView.childByParent)],
    [pending, multiView.childByParent]
  )
  useGenerationQueueNotice(submittedGenerations, historyQ.items)
  const {
    submit: submitMultiViewTask,
    forget: forgetMultiView,
    confirmTerminal: confirmMultiViewTerminal,
  } = multiView
  const hasActiveMultiView = useCallback(
    (parent: string) =>
      multiView.submittingParent === parent ||
      hasActiveMultiViewChild(
        multiView.childByParent[parent],
        storedBoards.get(parent)
      ),
    [multiView.childByParent, multiView.submittingParent, storedBoards]
  )
  const uploadLibrary = useUploadLibrary()
  const stylingSubjectsCountRef = useRef(0)
  stylingSubjectsCountRef.current = styling.state.subjectImages.length
  const stylingUploader = useCharacterUploads({
    uploadImage: (file, onProgress, signal) =>
      uploadLibrary.upload(file, 'image', undefined, onProgress, signal),
    addCharacter: (source) => {
      const target = stylingPickerTargetRef.current
      if (target?.kind === 'slot') {
        styling.setReference(target.slot, {
          slot: target.slot,
          url: source.url,
          title: source.fileName,
        })
        setStylingPickerTarget(null)
        return
      }
      styling.addSubjectImages([
        { url: source.url, title: source.fileName, source: 'upload' },
      ])
      if (stylingSubjectsCountRef.current + 1 >= MAX_STYLING_SUBJECTS) {
        setStylingPickerTarget(null)
      }
    },
    imageLimit: () =>
      stylingPickerTargetRef.current?.kind === 'slot'
        ? 1
        : MAX_STYLING_SUBJECTS,
    selectedCount: () =>
      stylingPickerTargetRef.current?.kind === 'slot'
        ? 0
        : stylingSubjectsCountRef.current,
    onLimit: (allowed) =>
      toast.warning(
        t('Select up to {{count}} images at once', { count: allowed })
      ),
  })
  const [hiddenIds, setHiddenIds] = useState<Set<string>>(() => hiddenTaskIds())
  const {
    viewStack,
    setViewTask,
    onOpenReference,
    onPreviewVideo,
    onPreviewImage,
    onPreviewBack,
    closePreview,
  } = usePreviewStack({
    accountId,
    historyItems: historyQ.items,
    uploadedImages: uploadLibrary.images,
    uploadedVideos: uploadLibrary.videos,
    hiddenIds,
  })
  const [mobileCreating, setMobileCreating] = useState(() => !search.recreate)
  const [source, setSource] = useState<InfluencerSource>(() => readSource())
  const [exploreTab, setExploreTab] = useState<InfluencerExploreTab>(() =>
    readExploreTab()
  )
  const [previewPreset, setPreviewPreset] = useState<ExplorePreset | null>(null)
  const [previewMotion, setPreviewMotion] =
    useState<MotionExplorePreset | null>(null)
  const [multiViewParent, setMultiViewParent] = useState<TaskRecord | null>(
    null
  )
  const previousAccount = useRef(accountId)
  const { resetAll: resetStylingAll } = styling
  useEffect(() => {
    if (previousAccount.current === accountId) return
    previousAccount.current = accountId
    resetMotion()
    resetBuilder()
    resetStylingAll()
    resetUpscale()
    setStylingPickerTarget(null)
    stylingPickerTargetRef.current = null
    setMultiViewParent(null)
  }, [accountId, resetMotion, resetBuilder, resetStylingAll, resetUpscale])
  const [publishTask, setPublishTask] = useState<TaskRecord | null>(null)
  const [publishing, setPublishing] = useState(false)
  const recreateHandled = useRef(false)
  const motionApplyRequest = useRef(0)
  const applyingCatalogMotion = useRef(false)
  /** 窄屏下左侧面板在 Explore 之上，套用预设后需要把它滚回视野。 */
  const builderRef = useRef<HTMLElement | null>(null)
  const assetsRef = useRef<HTMLElement>(null)
  const upscaleAssetsRef = useRef<HTMLElement>(null)
  const stylingAssetsRef = useRef<HTMLDivElement>(null)
  const [builderPickerOpen, setBuilderPickerOpen] = useState(false)

  const onSourceChange = useCallback((next: InfluencerSource) => {
    setSource(next)
    writeSource(next)
  }, [])

  const onExploreTabChange = useCallback((next: InfluencerExploreTab) => {
    setExploreTab(next)
    writeExploreTab(next)
  }, [])

  const liveExploreCatalogQ = useQuery({
    queryKey: ['influencer-explore-catalog-web'],
    queryFn: ({ signal }) => fetchExploreCatalog(signal),
    staleTime: 5 * 60_000,
    enabled: exploreTab === 'presets',
    retry: 1,
  })
  const liveExploreFeedQ = useQuery({
    queryKey: ['influencer-explore-feed-web'],
    queryFn: ({ signal }) => fetchExploreFeed({ pageSize: 40 }, signal),
    staleTime: 5 * 60_000,
    enabled: exploreTab === 'trends',
    retry: 1,
  })

  const motionPresets = useMemo(
    () =>
      liveExploreCatalogQ.data && liveExploreCatalogQ.data.presets.length > 0
        ? liveExploreCatalogQ.data.presets
        : motionExplorePresets(),
    [liveExploreCatalogQ.data]
  )
  const trendPresets = useMemo(
    () =>
      liveExploreFeedQ.data && liveExploreFeedQ.data.items.length > 0
        ? liveExploreFeedQ.data.items
        : communityTrendPresets(),
    [liveExploreFeedQ.data]
  )

  const presets = useMemo(() => usablePresets(taxonomy), [taxonomy])
  // 自制条目排在静态竞品预设之前：管理员刚发布的形象应当第一眼可见。
  const published = useMemo(
    () => publishedPresets(presetsQ.data, taxonomy),
    [presetsQ.data, taxonomy]
  )
  const explorePresets = useMemo(
    () => [...published, ...presets],
    [published, presets]
  )

  useEffect(() => {
    setPublicAnalyticsIds(
      'preset',
      explorePresets.map((preset) => preset.id)
    )
  }, [explorePresets])

  const looks = useReferenceTemplateCatalog(exploreTab === 'styling')
  const isExploreLoading =
    exploreTab === 'styling'
      ? looks.isPending
      : (taxonomyQ.isPending && !taxonomy) ||
        (presetsQ.isPending && !presetsQ.data && !presetsQ.isError)

  const optionsData = optionsQ.isError ? null : (optionsQ.data ?? null)
  const optionsImageResolved = useMemo(
    () => resolveOptionsImageRoute(optionsData),
    [optionsData]
  )
  const models = useMemo(() => imageModels(pricingQ.data), [pricingQ.data])
  // The gateway is the source of truth: prefer /api/influencer/v1/options
  // private routing for primary image generation, and fall back to public
  // routes when options are unavailable or unsupported.
  const legacyImageRoute = useMemo(
    () => resolveImageRoute(models, groupsQ.data, pricingQ.data?.group_ratio),
    [models, groupsQ.data, pricingQ.data?.group_ratio]
  )
  const imageRoute = optionsImageResolved?.route ?? legacyImageRoute
  const modelRow = useMemo(
    () =>
      models.find(
        (m) => m.model_name === (imageRoute?.model ?? builder.state.model)
      ),
    [models, imageRoute, builder.state.model]
  )

  // A stale draft cannot select another ID than the one the gateway sells.
  useEffect(() => {
    if (imageRoute && currentImageModel !== imageRoute.model) {
      setImageModel(imageRoute.model)
    }
  }, [imageRoute, currentImageModel, setImageModel])

  const imageGroup = imageRoute?.group ?? null
  const quote = useMemo(
    () =>
      optionsImageResolved?.quote ??
      (imageGroup
        ? quoteCredits(modelRow, imageGroup, pricingQ.data?.group_ratio)
        : null),
    [optionsImageResolved, modelRow, imageGroup, pricingQ.data?.group_ratio]
  )
  const multiViewQuote = quote
  let multiViewDisabledReason = ''
  if (builder.imageUploading || generationBusy) {
    multiViewDisabledReason = t(
      'Wait for the current upload or submission to finish'
    )
  } else if (!isGuest && (!imageRoute || !multiViewQuote)) {
    multiViewDisabledReason = t(
      'Style reference is not available for this model'
    )
  }
  const stylingRoute = useMemo(
    () =>
      resolveOptionsStylingRoute(
        optionsData,
        pricingQ.isError ? undefined : pricingQ.data,
        groupsQ.isError ? undefined : groupsQ.data,
        styling.state.preferredModel
      ) ??
      resolveStylingRoute(
        pricingQ.isError ? undefined : pricingQ.data,
        groupsQ.isError ? undefined : groupsQ.data,
        styling.state.preferredModel
      ),
    [
      optionsData,
      pricingQ.isError,
      pricingQ.data,
      groupsQ.isError,
      groupsQ.data,
      styling.state.preferredModel,
    ]
  )
  const stylingQuote = stylingRoute?.quote ?? null
  // The video surface bills per second from /api/influencer/v1/options or the
  // fallback resolution tier group.
  const motionQuote = useMemo(
    () =>
      hasOptionsVideoResolution(optionsData, motion.resolution)
        ? quoteOptionsVideoCredits(
            optionsData,
            motion.resolution,
            motion.durationSec,
            motion.mode
          )
        : quoteVideoCredits(
            pricingQ.data,
            groupsQ.data,
            motion.resolution,
            motion.durationSec
          ),
    [
      optionsData,
      pricingQ.data,
      groupsQ.data,
      motion.resolution,
      motion.durationSec,
      motion.mode,
    ]
  )
  // All three modes share one model line, so the per-second quote computed
  // from the reference clip is also the recreation's pre-submit amount.
  const videoQuote = motionQuote

  const upscaleQuote = useMemo(() => {
    if (
      isGuest ||
      upscale.optionsPending ||
      upscale.optionsError ||
      upscale.serviceUnavailable
    ) {
      return null
    }
    if (upscale.mediaType === 'image') {
      return quoteImageUpscaleCredits(upscale.activeImageModel, {
        resolution: upscale.imageResolution,
        imageCount: upscale.imageSourceTask
          ? 1
          : Math.max(1, upscale.imageItems.length),
      })
    }
    const videoSource = upscale.videoSource
    const durationSec =
      videoSource?.kind === 'upload' ? videoSource.durationSec : undefined
    const sourceShortEdge =
      videoSource?.kind === 'upload' && videoSource.width && videoSource.height
        ? Math.min(videoSource.width, videoSource.height)
        : undefined
    return quoteVideoUpscaleCredits(upscale.activeVideoModel, {
      resolution: upscale.videoResolution,
      resolutionLimit: upscale.resolutionLimit,
      fps: upscale.fps,
      durationSec,
      sourceShortEdge,
    })
  }, [
    isGuest,
    upscale.optionsPending,
    upscale.optionsError,
    upscale.serviceUnavailable,
    upscale.mediaType,
    upscale.activeImageModel,
    upscale.imageResolution,
    upscale.imageSourceTask,
    upscale.imageItems.length,
    upscale.activeVideoModel,
    upscale.videoResolution,
    upscale.resolutionLimit,
    upscale.fps,
    upscale.videoSource,
  ])

  const { submit: submitMotionTask } = motionSubmit
  const onGenerationAccepted = useCallback((origin: PaywallOrigin) => {
    if (origin !== 'multiview') {
      setSource('history')
      setMobileCreating(false)
      writeSource('history')
    }
  }, [])
  const onResumeAccepted = useCallback(() => {
    setViewTask(null)
    setMultiViewParent(null)
  }, [setViewTask])
  const {
    paywall,
    paywallTarget,
    isSubmitInFlight,
    submitGeneration,
    onTopUpTask,
    openVideoPaywall,
    closePaywall,
    checkResumeAfterPayment,
    handleSubscribed,
  } = usePaywallRecovery({
    accountId,
    isGuest,
    historyItems: historyQ.items,
    submittedGenerations,
    storedBoards,
    pricing: pricingQ.isError ? undefined : pricingQ.data,
    groups: groupsQ.isError ? undefined : groupsQ.data,
    options: optionsData,
    outputCapabilities: motion.outputCapabilities,
    hasActiveMultiView,
    submitSheet: submit,
    submitStyling: stylingSubmit.submit,
    submitMotion: submitMotionTask,
    submitUpscale: upscaleSubmit.submit,
    submitMultiView: submitMultiViewTask,
    confirmMultiViewTerminal,
    onGenerationAccepted,
    onResumeAccepted,
  })

  const canGenerate = useMemo(() => {
    if (!taxonomy) return false
    // Guests click "Log in" — the button is a sign-in entry, not a form
    // submit, so it must never be disabled for an empty selection.
    if (isGuest) return true
    if (!quote) return false
    const tot = totalSelected(builder.state.selection)
    if (!isCharacterTier(builder.state.tier)) return false
    if (
      !isAnimalTier(builder.state.tier) &&
      tot === 0 &&
      !builder.state.imageUrl.trim()
    ) {
      return false
    }
    if (!builder.state.model || !imageRoute) {
      return false
    }
    return true
  }, [
    isGuest,
    taxonomy,
    builder.state.selection,
    builder.state.tier,
    builder.state.imageUrl,
    builder.state.model,
    quote,
    imageRoute,
  ])

  /** The look a guest would lose by leaving for sign-in — snapshot every time. */
  const currentDraft = useCallback(
    () => ({
      tier: builder.state.tier,
      selection: builder.state.selection,
      locks: builder.locks,
      brief: '',
      seed: builder.state.seed,
      imageUrl: builder.state.imageUrl,
      imageMimeType: builder.state.imageMimeType,
      model: builder.state.model,
      group: imageGroup ?? '',
      vendorId: builder.state.vendorId,
    }),
    [builder.state, builder.locks, imageGroup]
  )

  /**
   * Submits the panel as it stands, or an explicit sheet when the caller has
   * just written one (Regenerate applies a task and submits it in one step, so
   * reading the panel here would send the previous look).
   */
  const doSubmit = useCallback(
    async (sheet?: SubmitSheet): Promise<boolean> => {
      if (
        !taxonomy ||
        builder.isImageUploading() ||
        generationBusy ||
        isSubmitInFlight()
      ) {
        return false
      }
      const next: SubmitSheet = sheet ?? {
        tier: builder.state.tier,
        selection: builder.state.selection,
        seed: builder.state.seed,
        image_url: builder.state.imageUrl,
      }
      if (!isCharacterTier(next.tier)) {
        toast.error(t('This character type cannot be reused'))
        return false
      }
      const conflict = conflictMessage(next.tier, next.selection)
      if (conflict) {
        toast.error(t(conflict))
        return false
      }
      const imageUrl = next.image_url?.trim() || undefined
      if (
        !imageUrl &&
        !isAnimalTier(next.tier) &&
        totalSelected(next.selection) === 0
      ) {
        return false
      }
      if (!imageRoute || !quote) {
        toast.error(
          imageUrl
            ? t('Style reference is not available for this model')
            : t('No available models')
        )
        return false
      }
      return submitGeneration(
        { origin: 'image', body: sheetSubmitBody(next, imageRoute) },
        quote.credits
      )
    },
    [
      taxonomy,
      builder,
      generationBusy,
      imageRoute,
      quote,
      isSubmitInFlight,
      submitGeneration,
      t,
    ]
  )

  const doSubmitMotion = useCallback(async () => {
    if (
      motion.isVideoPreparing() ||
      motion.isCharacterUploading() ||
      builder.isImageUploading() ||
      generationBusy ||
      isSubmitInFlight()
    ) {
      return
    }
    if (motion.video?.kind === 'preset') {
      toast.error(
        t('Built-in templates are not available yet. Upload your own clip.')
      )
      return
    }
    let body: ReturnType<typeof buildMotionSubmitPayload>
    try {
      body = buildMotionSubmitPayload({
        mode: motion.mode,
        prompt: motion.effectivePrompt,
        character: motion.character,
        characters:
          motion.mode === 'recreate'
            ? motion.recreateImages
            : motion.characters,
        video: motion.video,
        resolution: motion.resolution,
        outputCapabilities: motion.outputCapabilities,
      })
    } catch (error) {
      toast.error(
        submitFailureText(t, error, {
          prefixKey: 'Video generation failed to start: {{msg}}',
          fallbackKey: 'Video generation failed to start. Please try again.',
        })
      )
      return
    }
    if (body) {
      await submitGeneration(
        { origin: 'video', body },
        videoQuote?.credits ?? null
      )
    }
  }, [
    builder,
    generationBusy,
    isSubmitInFlight,
    motion,
    submitGeneration,
    videoQuote,
    t,
  ])

  const doSubmitUpscale = useCallback(async () => {
    if (
      upscale.isImageUploading() ||
      upscale.isVideoUploading() ||
      generationBusy ||
      isSubmitInFlight()
    ) {
      return
    }
    const validation = upscale.buildSubmitBody()
    if (!validation.ok) {
      toast.error(validation.message)
      return
    }
    await submitGeneration(
      { origin: 'upscale', body: validation.body },
      upscaleQuote?.credits ?? null
    )
  }, [
    generationBusy,
    isSubmitInFlight,
    submitGeneration,
    upscale,
    upscaleQuote?.credits,
  ])

  /** 被硬冲突修正掉的选项必须说出来，否则用户只会看到自己没点过的一项消失。 */
  const notifyRemovedPicks = useCallback(
    (removed: RemovedPick[]) => {
      if (!removed.length) return
      toast.warning(
        t(
          '{{options}} removed: not compatible with the rest of this look in this mode.',
          {
            options: removed.map((r) => t(r.label)).join(', '),
          }
        )
      )
    },
    [t]
  )

  /**
   * Applies an inspiration preset to the sidebar. Mirrors the upstream
   * behaviour: the preset is a whole look, so the tier and every pick are
   * replaced together, and no generation is triggered here — the user still
   * reviews the panel and presses Generate.
   */
  const onApplyPreset = useCallback(
    (preset: ExplorePreset) => {
      const applied = taxonomy ? applyPresetSelection(preset, taxonomy) : null
      if (!applied) {
        toast.error(
          t('Preset settings are being updated. Please try again later.')
        )
        return
      }
      const { removed } = builder.applyLook({
        tier: preset.tier,
        values: applied.selection,
        seed: preset.seed,
      })
      if (isGuest) {
        trackInfluencerEvent(INFLUENCER_ANALYTICS_EVENTS.PRESET_APPLY_GUEST, {
          preset: preset.id,
        })
      }
      setPreviewPreset(null)
      setMobileCreating(true)
      setImageSubMode('design')
      onWorkbenchModeChange('image')
      toast.success(t('Character settings applied to the sidebar'))
      notifyRemovedPicks(removed)
      builderRef.current?.scrollIntoView({ block: 'start', behavior: 'smooth' })
    },
    [builder, taxonomy, notifyRemovedPicks, isGuest, t, onWorkbenchModeChange]
  )

  const motionApplyBlockedReason = useCallback(
    (preset: MotionExplorePreset): string | undefined => {
      const key = motionPresetApplyBlockedKey(
        preset,
        motion.resolution,
        motion.outputCapabilities
      )
      return key ? t(key) : undefined
    },
    [motion.resolution, motion.outputCapabilities, t]
  )

  /**
   * Applies a motion preset or community trend to the video form: the clip's
   * public URL fills the driving-video slot, the preset's own mode switches
   * the form, and the user still reviews the panel and presses Generate —
   * matching how character presets apply without submitting.
   */
  const onApplyMotion = useCallback(
    async (preset: MotionExplorePreset) => {
      const applyId = ++motionApplyRequest.current
      applyingCatalogMotion.current = true
      try {
        const accepted = await motion.setRemoteVideo(
          preset.referenceVideoUrl ?? preset.videoUrl,
          preset.title,
          preset.videoUrl,
          preset.mode,
          preset.videoMetadata
        )
        if (!accepted || applyId !== motionApplyRequest.current) return
        motion.setMode(preset.mode, false)
        motion.setPrompt(preset.description ?? preset.title)
        setPreviewMotion(null)
        setMobileCreating(true)
        if (workbenchMode !== 'video') {
          setWorkbenchMode('video')
          writeWorkbenchMode('video')
        }
        toast.success(t('Motion preset applied to the sidebar'))
        builderRef.current?.scrollIntoView({
          block: 'start',
          behavior: 'smooth',
        })
      } finally {
        if (applyId === motionApplyRequest.current) {
          applyingCatalogMotion.current = false
        }
      }
    },
    [motion, workbenchMode, t]
  )

  const onSelectVideoTemplate = useCallback(
    async (preset: MotionExplorePreset) => {
      const applyId = ++motionApplyRequest.current
      applyingCatalogMotion.current = true
      try {
        const accepted = await motion.setRemoteVideo(
          preset.referenceVideoUrl ?? preset.videoUrl,
          preset.title,
          preset.videoUrl,
          motion.mode,
          preset.videoMetadata
        )
        if (!accepted || applyId !== motionApplyRequest.current) return
        toast.success(t('Motion preset applied to the sidebar'))
      } finally {
        if (applyId === motionApplyRequest.current) {
          applyingCatalogMotion.current = false
        }
      }
    },
    [motion, t]
  )

  const turnToMotionDisabledReason = (task: TaskRecord): string | undefined => {
    const url = taskAbsoluteImageUrl(task)
    if (!url || !url.startsWith('https://')) return t('No preview available')
    if (
      motion.characters.length >= MOTION_MAX_IMAGES &&
      !motion.characters.some((item) => item.url === url)
    ) {
      return t('Up to 30 reference images')
    }
    return undefined
  }

  const onTurnToMotion = (task: TaskRecord): void => {
    if (
      isVideoTask(task) ||
      !isSuccessStatus(task) ||
      turnToMotionDisabledReason(task)
    ) {
      return
    }
    const url = taskAbsoluteImageUrl(task)
    if (!url) return
    void resolveTaskCharacterSource(task, url, t('Character'), historyQ.items)
      .then((source) => {
        motion.addCharacter(source)
        onWorkbenchModeChange('video')
        setMobileCreating(true)
        setViewTask(null)
      })
      .catch((error) => {
        toastInfluencerError(t, error, 'Something went wrong!')
      })
  }

  const upscaleTaskDisabledReason = (task: TaskRecord): string | undefined => {
    if (!isSuccessStatus(task) || !task.task_id) {
      return t('No preview available')
    }
    const url = isVideoTask(task) ? taskVideoUrl(task) : taskImageUrl(task)
    return url ? undefined : t('No preview available')
  }

  const onUpscaleTask = useCallback(
    (task: TaskRecord) => {
      requireLogin('generate', currentDraft(), () => {
        if (upscale.isImageUploading() || upscale.isVideoUploading()) return
        if (!upscale.applySourceTask(task)) {
          toast.error(t('No preview available'))
          return
        }
        onWorkbenchModeChange('upscale')
        setViewTask(null)
        setMobileCreating(true)
        toast.success(t('Form filled from task'))
      })
    },
    [currentDraft, onWorkbenchModeChange, requireLogin, setViewTask, t, upscale]
  )

  const onApplyStylingPreset = useCallback(
    (preset: StylingPreset) => {
      styling.applyPreset(preset)
      setImageSubMode('styling')
      setMobileCreating(true)
      onWorkbenchModeChange('image')
      toast.success(t('Styling look applied to the sidebar'))
      builderRef.current?.scrollIntoView({ block: 'start', behavior: 'smooth' })
    },
    [styling, onWorkbenchModeChange, t]
  )

  const doSubmitStyling = useCallback(async (): Promise<boolean> => {
    if (stylingUploader.uploading || generationBusy || isSubmitInFlight()) {
      return false
    }
    if (styling.state.subjectImages.length === 0) {
      toast.error(t('Add at least one character reference'))
      return false
    }
    if (!stylingRoute) {
      toast.error(t('No available models'))
      return false
    }
    return submitGeneration(
      {
        origin: 'styling',
        body: {
          model: stylingRoute.model,
          group: stylingRoute.group,
          subject_images: styling.state.subjectImages.map((item) => item.url),
          subject_pins: styling.state.subjectImages.some((item) => item.pin)
            ? styling.state.subjectImages.map((item) => item.pin ?? null)
            : undefined,
          references: styling.referencesList,
          selection: styling.state.selection,
          view_mode: styling.state.viewMode,
          aspect_ratio: styling.state.aspectRatio,
          user_prompt: styling.state.promptOpen
            ? styling.state.userPrompt.trim() || undefined
            : undefined,
        },
      },
      stylingQuote?.credits ?? null
    )
  }, [
    stylingUploader.uploading,
    generationBusy,
    isSubmitInFlight,
    styling.state,
    styling.referencesList,
    stylingRoute,
    stylingQuote?.credits,
    submitGeneration,
    t,
  ])

  let exploreContent
  if (isExploreLoading) {
    exploreContent = <ExploreSkeleton />
  } else if (exploreTab === 'influencers') {
    exploreContent = (
      <ExplorePresetGrid
        presets={explorePresets}
        onPreview={setPreviewPreset}
        onApply={onApplyPreset}
      />
    )
  } else if (exploreTab === 'styling' && looks.isError) {
    exploreContent = (
      <EmptyState
        title={t('Failed to load reference templates')}
        action={
          <Button variant='outline' onClick={() => void looks.refetch()}>
            {t('Retry')}
          </Button>
        }
      />
    )
  } else if (exploreTab === 'styling') {
    exploreContent = (
      <ExploreStylingGrid
        presets={looks.data?.presets ?? []}
        onApply={onApplyStylingPreset}
      />
    )
  } else {
    exploreContent = (
      <ExploreMotionGrid
        presets={exploreTab === 'presets' ? motionPresets : trendPresets}
        onPreview={setPreviewMotion}
        onApply={onApplyMotion}
        applyBlockedReason={motionApplyBlockedReason}
      />
    )
  }

  /**
   * Fills the panel from a saved task and returns the sheet that was actually
   * written, so a caller that submits right away submits this task rather than
   * whatever the panel happened to hold before.
   */
  const onRecreate = useCallback(
    (task: TaskRecord): SubmitSheet | null => {
      const meta = parseTaskMeta(task)
      if (!meta) {
        toast.error(t('This task does not carry sheet parameters'))
        return null
      }
      const applied = builder.applyLook({
        tier: meta.tier,
        values: meta.selection,
        seed: meta.seed,
        image_url: meta.image_url,
      })
      toast.success(t('Form filled from task'))
      notifyRemovedPicks(applied.removed)
      return {
        tier: meta.tier,
        selection: applied.selection,
        seed: meta.seed ? String(meta.seed) : '',
        image_url: meta.image_url,
      }
    },
    [builder, notifyRemovedPicks, t]
  )

  const onRegenerate = useCallback(
    (task: TaskRecord) => {
      requireLogin('regenerate', currentDraft(), () => {
        if (
          builder.isImageUploading() ||
          motion.isCharacterUploading() ||
          upscale.isImageUploading() ||
          upscale.isVideoUploading()
        ) {
          return
        }
        const kind = taskKind(task)
        if (kind === 'motion') {
          const body = parseStoredMotionPayload(task.properties?.input)
          if (!body) return
          void motion.restoreTask(body).then((accepted) => {
            if (!accepted) return
            onWorkbenchModeChange('video')
            toast.success(t('Form filled from task'))
          })
        } else if (kind === 'image_upscale' || kind === 'video_upscale') {
          if (!upscale.restoreFromTask(task, historyQ.items)) {
            toast.error(t('This task does not carry upscale parameters'))
            return
          }
          onWorkbenchModeChange('upscale')
          toast.success(t('Form filled from task'))
        } else if (kind === 'styling') {
          const stylingMeta = parseStylingMeta(task)
          if (!stylingMeta) {
            toast.error(t('This task does not carry styling parameters'))
            return
          }
          styling.recreateFromMeta({
            subjectImages: stylingMeta.subject_images,
            subjectPins: stylingMeta.subject_pins,
            references: stylingMeta.references,
            selection: stylingMeta.selection,
            viewMode: stylingMeta.view_mode,
            aspectRatio: stylingMeta.aspect_ratio,
            userPrompt: stylingMeta.user_prompt,
            model: stylingMeta.model,
          })
          setImageSubMode('styling')
          onWorkbenchModeChange('image')
          toast.success(t('Form filled from task'))
        } else {
          if (!onRecreate(task)) return
          setImageSubMode('design')
          onWorkbenchModeChange('image')
        }
        setViewTask(null)
        setMobileCreating(true)
      })
    },
    [
      builder,
      historyQ.items,
      motion,
      styling,
      upscale,
      requireLogin,
      currentDraft,
      onRecreate,
      onWorkbenchModeChange,
      setViewTask,
      t,
    ]
  )

  const onRestyleResult = useCallback(
    (task: TaskRecord) => {
      const url = taskAbsoluteImageUrl(task)
      if (!url) return
      styling.restyleFromResult(url)
      setImageSubMode('styling')
      onWorkbenchModeChange('image')
      setViewTask(null)
      setMobileCreating(true)
      toast.success(t('Form filled from task'))
    },
    [styling, onWorkbenchModeChange, setViewTask, t]
  )

  const multiViewBody = useCallback(
    (parent: TaskRecord): MultiViewSubmitBody | null => {
      if (!imageRoute || !canDeriveMultiView(parent)) return null
      const imageUrl = taskAbsoluteImageUrl(parent)
      if (!imageUrl) return null
      return {
        model: imageRoute.model,
        group: imageRoute.group,
        parentTaskId: taskKey(parent),
        imageUrl,
        size: MULTIVIEW_SIZE,
      }
    },
    [imageRoute]
  )

  // Derived boards stay attached to the originating character card.
  const onGenerateMultiView = useCallback(
    async (task: TaskRecord): Promise<boolean> => {
      if (isGuest) {
        requireLogin('multiview', currentDraft(), () => {})
        return false
      }
      if (builder.isImageUploading() || generationBusy || isSubmitInFlight()) {
        return false
      }
      if (!canDeriveMultiView(task)) return false
      if (!imageRoute || !multiViewQuote) {
        toast.error(t('Style reference is not available for this model'))
        return false
      }
      const body = multiViewBody(task)
      if (!body) {
        toast.error(t('No image available for multi-view generation'))
        return false
      }
      return submitGeneration(
        { origin: 'multiview', body },
        multiViewQuote.credits
      )
    },
    [
      builder,
      generationBusy,
      imageRoute,
      multiViewQuote,
      isGuest,
      requireLogin,
      currentDraft,
      multiViewBody,
      isSubmitInFlight,
      submitGeneration,
      t,
    ]
  )

  // A `?recreate=` deep link names a history record, so surface the gallery it
  // belongs to instead of leaving the user on the inspiration library.
  useEffect(() => {
    if (!search.recreate) return
    setSource('history')
    setMobileCreating(false)
    writeSource('history')
  }, [search.recreate])

  // Recreate deep-link support: ?recreate=<task-id>
  // The target may sit beyond the pages loaded so far, so a miss reads that one
  // record directly instead of paging until it shows up.
  useEffect(() => {
    if (recreateHandled.current) return
    const target = search.recreate
    if (!target || !taxonomy || !historyQ.items.length) return
    const local = historyQ.items.find(
      (x) => x.task_id === target || String(x.id) === target
    )
    if (local) {
      recreateHandled.current = true
      onRecreate(local)
      return
    }
    let cancelled = false
    void (async () => {
      try {
        const { items } = await fetchInfluencerTasks({
          task_id: target,
          page_size: 1,
        })
        if (cancelled || recreateHandled.current) return
        const record =
          items.find((x) => x.task_id === target || String(x.id) === target) ??
          items[0]
        if (!record) return
        recreateHandled.current = true
        onRecreate(record)
      } catch {
        // Best-effort: the gallery itself already reports load failures.
      }
    })()
    return () => {
      cancelled = true
    }
  }, [search.recreate, taxonomy, historyQ.items, onRecreate])

  const visibleTasks = useMemo(
    () =>
      historyQ.items.filter((x) => !hiddenIds.has(String(x.task_id || x.id))),
    [historyQ.items, hiddenIds]
  )

  const visiblePending = useMemo(
    () => pending.filter((task) => !hiddenIds.has(taskKey(task))),
    [pending, hiddenIds]
  )

  // 画廊只渲染角色主图；多视角任务按父任务编号挂到对应卡片上，
  // 刚从本页提交、尚未出现在历史里的那条以本地状态为准（更新更及时）。
  const partitioned = useMemo(
    () => partitionTasks(visibleTasks),
    [visibleTasks]
  )
  const childByParent = useMemo(() => {
    const merged = new Map(partitioned.childByParent)
    for (const [parent, child] of Object.entries(multiView.childByParent)) {
      const latest = latestMultiViewChild(child, merged.get(parent))
      if (latest) merged.set(parent, latest)
    }
    return merged
  }, [partitioned.childByParent, multiView.childByParent])

  const multiViewChild = multiViewParent
    ? (childByParent.get(taskKey(multiViewParent)) ?? null)
    : null

  // Hiding a parent drops its derived row from view while it still holds a slot.
  const onDelete = useCallback(
    (task: TaskRecord) => {
      if (hasActiveMultiView(taskKey(task))) return
      requireLogin('delete', currentDraft(), () => {
        setHiddenIds(hideTask(String(task.task_id || task.id)))
        setViewTask(null)
        toast.success(t('Removed from gallery'))
      })
    },
    [hasActiveMultiView, requireLogin, currentDraft, setViewTask, t]
  )

  /** Fills the video form with an existing reference, as Turn to motion does; never submits. */
  const showVideoForm = useCallback(() => {
    onWorkbenchModeChange('video')
    setMobileCreating(true)
    closePreview()
  }, [onWorkbenchModeChange, closePreview])
  const referenceImageDisabledReason = (url: string): string | undefined => {
    if (!url.startsWith('https://')) return t('No preview available')
    if (
      motion.characters.length >= MOTION_MAX_IMAGES &&
      !motion.characters.some((item) => item.url === url)
    ) {
      return t('Up to 30 reference images')
    }
    return undefined
  }

  const onDeleteMultiView = useCallback(() => {
    if (!multiViewParent || hasActiveMultiView(taskKey(multiViewParent))) {
      return
    }
    const parentId = taskKey(multiViewParent)
    if (multiViewChild) {
      setHiddenIds(
        hideTask(String(multiViewChild.task_id || multiViewChild.id))
      )
    }
    forgetMultiView(parentId)
    setMultiViewParent(null)
    toast.success(t('Removed from gallery'))
  }, [multiViewParent, multiViewChild, forgetMultiView, hasActiveMultiView, t])

  const onRegenerateMultiView = useCallback(() => {
    if (!multiViewParent) return
    void onGenerateMultiView(multiViewParent).then((accepted) => {
      if (accepted) setMultiViewParent(null)
    })
  }, [multiViewParent, onGenerateMultiView])

  // 发布弹窗要同时展示角色主图与该形象的多视角设定板（存在时）。
  const publishChild = publishTask
    ? (childByParent.get(taskKey(publishTask)) ?? null)
    : null

  /**
   * 发布：素材字节由这里统一抓取，服务端只接受图片字节与名称，
   * 档位与选项一律以数据库中的任务记录为准。
   * 任何一步失败都保持弹窗打开，绝不留下“半发布”的状态。
   */
  const onPublishSubmit = useCallback(
    async (input: { name: string }) => {
      const task = publishTask
      if (!task || isGuest) return
      setPublishing(true)
      try {
        const imageUrl = taskImageUrl(task)
        if (!imageUrl) {
          throw new Error(t('The character image is no longer available.'))
        }
        const previewRes = await fetch(imageUrl)
        if (!previewRes.ok) {
          throw new Error(
            t(
              'The character image could not be read. The material may have expired.'
            )
          )
        }
        const preview = await previewRes.blob()

        // 设定板缺失（或已过期）不阻塞发布：服务端会退回用主图充当设定图。
        let sheet: Blob | undefined
        const boardUrl = publishChild ? taskImageUrl(publishChild) : null
        if (boardUrl) {
          const boardRes = await fetch(boardUrl)
          if (boardRes.ok) sheet = await boardRes.blob()
        }

        await publishInfluencerPreset({
          taskId: taskKey(task),
          name: input.name,
          preview,
          sheet,
        })
        toast.success(t('Published to the inspiration library'))
        void queryClient.invalidateQueries({
          queryKey: ['influencer', 'presets'],
        })
        setPublishTask(null)
      } catch (e) {
        toast.error(
          submitFailureText(t, e, {
            prefixKey: 'Failed to publish: {{msg}}',
            fallbackKey: 'Request failed',
          })
        )
        // 让弹窗就地显示同一条原因，用户可直接改名重试。
        throw e
      } finally {
        setPublishing(false)
      }
    },
    [publishTask, publishChild, queryClient, isGuest, t]
  )

  /** 下架：先删行与素材，再让灵感库重新拉取。 */
  const onRemovePreset = useCallback(
    async (preset: ExplorePreset) => {
      try {
        await deletePublishedPreset(preset.id)
        void queryClient.invalidateQueries({
          queryKey: ['influencer', 'presets'],
        })
        setPreviewPreset(null)
        toast.success(t('Removed from the inspiration library'))
      } catch (e) {
        toast.error(
          submitFailureText(t, e, {
            prefixKey: 'Failed to remove: {{msg}}',
            fallbackKey: 'Request failed',
          })
        )
      }
    },
    [queryClient, t]
  )

  const referenceBusy = builder.imageUploading || submissionBusy
  const beforeReferencePick = () => {
    if (referenceBusy || builder.isImageUploading()) return false
    if (!isGuest) return true
    requireLogin('upload', currentDraft(), () => {})
    return false
  }
  // Video-surface image uploads presign a signed-in file; guests get the gate.
  const beforeMotionImagePick = () => {
    if (!isGuest) return true
    requireLogin('upload', currentDraft(), () => {})
    return false
  }

  // 左栏的两个面各自持有一个底部生成栏，切换 tab 时整块替换。用变量而不是在
  // JSX 里堆叠条件表达式，既保持可读，也避免嵌套三元。
  const imageGenerationUnavailable =
    !isGuest &&
    !optionsQ.isPending &&
    !pricingQ.isPending &&
    !groupsQ.isPending &&
    !quote
  const imageInputs = (
    <MediaSlot
      kind='image'
      variant='reference'
      label={t('Style reference')}
      hint=''
      accept='image/jpeg,image/png,image/webp'
      previewUrl={builder.state.imageUrl || undefined}
      busy={referenceBusy}
      uploading={builder.imageUploading}
      onPreviewImage={onPreviewImage}
      onBeforePick={beforeReferencePick}
      onOpenPicker={() => {
        if (!beforeReferencePick()) return
        setBuilderPickerOpen(true)
      }}
      onPick={(file) => {
        if (!referenceBusy) void builder.pickImage(file)
      }}
      onClear={() => {
        if (!referenceBusy) builder.setImageUrl('')
      }}
    />
  )
  let builderControls = <div className='flex-1' />
  if (taxonomy) {
    builderControls = (
      <BuilderPanel
        taxonomy={taxonomy}
        referenceSlot={imageInputs}
        tier={builder.state.tier}
        selection={builder.state.selection}
        locks={builder.locks}
        openGroups={builder.state.openGroups}
        onTier={(x) => {
          const { dropped, removed } = builder.switchTier(x)
          if (dropped.length) {
            toast.warning(
              t('{{n}} picks not visible in this tier were removed', {
                n: dropped.length,
              })
            )
          }
          notifyRemovedPicks(removed)
        }}
        onPick={(c, o) => {
          const msg = builder.pick(c, o)
          if (msg) toast.warning(t(msg))
        }}
        onToggleGroup={builder.toggleGroup}
      />
    )
  }

  // The dice is a no-op only when the visitor owns every visible category; the
  // disabled state says why instead of leaving a silent click.
  const rolledNothing = taxonomy
    ? rollableCount(taxonomy, builder.state.tier, builder.locks) === 0
    : true

  const builderFooter = (
    <GenerateBar
      summary={
        taxonomy ? (
          <CharacterSettingsSummary
            taxonomy={taxonomy}
            tier={builder.state.tier}
            selection={builder.state.selection}
            disabled={referenceBusy}
            onReset={() => {
              if (!referenceBusy) builder.resetFeatures()
            }}
          />
        ) : null
      }
      quote={isGuest ? null : quote}
      canGenerate={canGenerate && !referenceBusy && !generationBusy}
      submitting={submitting}
      isGuest={isGuest}
      ctaLabel={
        imageGenerationUnavailable ? t('Temporarily unavailable') : undefined
      }
      ctaTitle={
        imageGenerationUnavailable
          ? t('Image generation is temporarily unavailable')
          : undefined
      }
      onGenerate={() => {
        requireLogin('generate', currentDraft(), () => {
          void doSubmit()
        })
      }}
      onRandomize={() => builder.randomize()}
      randomizeDisabled={rolledNothing}
      randomizeHint={t('All traits are locked')}
    />
  )

  const openStylingPicker = useCallback((next: StylingPickerTarget) => {
    stylingPickerTargetRef.current = next
    setStylingPickerTarget(next)
  }, [])

  const stylingControls = (
    <StylingPanel
      taxonomy={stylingTaxonomy}
      quickPicks={stylingQuickPicksQ.data?.slots}
      state={styling.state}
      locks={styling.locks}
      assetsRef={stylingAssetsRef}
      disabled={submissionBusy || stylingUploader.uploading}
      uploading={stylingUploader.uploading}
      onOpenPicker={openStylingPicker}
      onUploadSubjectFiles={(files) => {
        if (!beforeReferencePick()) return
        stylingPickerTargetRef.current = { kind: 'subject' }
        void stylingUploader.pickFiles(files)
      }}
      onClearSubjects={styling.clearSubjectImages}
      onPickQuickTemplate={(slot, pick) => {
        styling.setReference(slot, {
          slot,
          url: pick.url,
          thumbUrl: pick.thumb_url,
          template_id: pick.id,
          revision: pick.revision,
          variant: pick.variant,
          title: resolvePickTitle(pick),
          prompt_only: pick.prompt_only,
        })
      }}
      onActivatePinnedReference={styling.activatePinnedReference}
      onClearReference={(slot) => styling.setReference(slot, null)}
      onPreviewImage={onPreviewImage}
      onToggleGroup={styling.toggleGroup}
      onPickOption={styling.pickOption}
      onViewModeChange={styling.setViewMode}
      onAspectRatioChange={styling.setAspectRatio}
      onPromptOpenChange={styling.setPromptOpen}
      onUserPromptChange={styling.setUserPrompt}
    />
  )

  const canGenerateStyling =
    isGuest || Boolean(stylingRoute && styling.state.subjectImages.length > 0)

  let stylingCtaTitle: string | undefined
  if (!isGuest && !stylingRoute) {
    stylingCtaTitle = t('Image generation is temporarily unavailable')
  } else if (!isGuest && styling.state.subjectImages.length === 0) {
    stylingCtaTitle = t('Add at least one character reference')
  }

  const stylingFooter = (
    <GenerateBar
      summary={
        <StylingSettingsSummary
          taxonomy={stylingTaxonomy}
          references={styling.state.references}
          selection={styling.state.selection}
          viewMode={styling.state.viewMode}
          aspectRatio={styling.state.aspectRatio}
          disabled={submissionBusy || stylingUploader.uploading}
          onReset={styling.resetParams}
        />
      }
      quote={isGuest ? null : stylingQuote}
      canGenerate={
        canGenerateStyling && !submissionBusy && !stylingUploader.uploading
      }
      submitting={stylingSubmit.submitting}
      isGuest={isGuest}
      ctaTitle={stylingCtaTitle}
      onGenerate={() => {
        requireLogin('generate', currentDraft(), () => {
          void doSubmitStyling()
        })
      }}
      onRandomize={() => styling.randomize()}
      randomizeDisabled={styling.rollableCount === 0}
      randomizeHint={t('All traits are locked')}
    />
  )

  const videoFooter = (
    <GenerateBar
      quote={isGuest ? null : videoQuote}
      canGenerate={
        (isGuest || motion.canSubmit) &&
        !referenceBusy &&
        !motion.videoPreparing
      }
      submitting={motionSubmit.submitting}
      isGuest={isGuest}
      ctaLabel='Generate video'
      onGenerate={() => {
        requireLogin('generate', currentDraft(), () => {
          void doSubmitMotion()
        })
      }}
    />
  )

  let upscaleCtaLabel = 'Start upscale'
  if (upscale.optionsPending) {
    upscaleCtaLabel = 'Loading upscale options'
  } else if (upscale.optionsError || upscale.serviceUnavailable) {
    upscaleCtaLabel = 'Temporarily unavailable'
  }

  const upscaleFooter = (
    <GenerateBar
      quote={upscaleQuote}
      canGenerate={
        (isGuest || upscale.canSubmit) &&
        !upscale.imageUploading &&
        !upscale.videoUploading &&
        !upscaleSubmit.submitting &&
        !submissionBusy
      }
      submitting={upscaleSubmit.submitting}
      isGuest={isGuest}
      ctaLabel={upscaleCtaLabel}
      ctaTitle={isGuest ? undefined : upscale.disabledReason}
      onGenerate={() => {
        requireLogin('generate', currentDraft(), () => {
          void doSubmitUpscale()
        })
      }}
    />
  )

  // 右栏内容：探索区是 hero + 三个 tab 的灵感货架；历史区签名前多一层游客态。
  // 抽成变量避免在 JSX 里堆嵌套三元。
  let rightContent
  if (source === 'explore') {
    rightContent = (
      <>
        <ExploreHero />
        <div className='flex justify-center pt-2'>
          <ExploreTabs value={exploreTab} onChange={onExploreTabChange} />
        </div>
        {exploreContent}
      </>
    )
  } else if (isGuest) {
    // Guests get a conversion touchpoint instead of the signed-in gallery —
    // nothing to fetch and nothing to pretend exists.
    rightContent = (
      <EmptyState
        title={t('No characters yet')}
        description={t('Sign in to see the characters you generate here.')}
      />
    )
  } else {
    rightContent = (
      <FeedGrid
        tasks={partitioned.roots}
        pending={visiblePending}
        childByParent={childByParent}
        isInitialLoading={historyQ.isInitialLoading}
        hasMore={historyQ.hasMore}
        isFetchingMore={historyQ.isFetchingMore}
        loadMoreFailed={historyQ.loadMoreFailed}
        onLoadMore={historyQ.loadMore}
        onView={setViewTask}
        onReloadPreview={() => {
          void historyQ.retry?.()
        }}
        onTopUp={onTopUpTask}
        onTurnToMotion={onTurnToMotion}
        turnToMotionDisabledReason={turnToMotionDisabledReason}
        onOpenMultiView={(parent) => setMultiViewParent(parent)}
      />
    )
  }

  const activeImageFooter =
    imageSubMode === 'styling' ? stylingFooter : builderFooter

  let activeFooter = activeImageFooter
  if (workbenchMode === 'video') activeFooter = videoFooter
  else if (workbenchMode === 'upscale') activeFooter = upscaleFooter

  const stylingSlotUrl =
    stylingPickerTarget?.kind === 'slot'
      ? styling.state.references[stylingPickerTarget.slot]?.url
      : undefined
  let stylingPickerSelectedUrls: string[]
  if (stylingPickerTarget?.kind === 'slot') {
    stylingPickerSelectedUrls = stylingSlotUrl ? [stylingSlotUrl] : []
  } else {
    stylingPickerSelectedUrls = styling.state.subjectImages.map(
      (item) => item.url
    )
  }

  return (
    <div className='influencer-page flex h-full min-h-0 flex-col bg-[var(--bg-app)] text-[var(--inf-txt)]'>
      {/* 卡片式双容器：左侧选项面板 + 右侧画廊，各自独立圆角浮层，用间隙分隔而非分割线。
          左栏 320px 与竞品实测一致（内容区 304 = 320 − 8×2）。 */}
      <div
        className={cn(
          'relative grid min-h-0 flex-1 grid-cols-1 grid-rows-[minmax(0,1fr)] gap-2 p-2 md:grid-cols-[320px_1fr] md:p-3',
          source === 'history' && 'inf-history-workspace'
        )}
      >
        {/* 左侧侧边栏：顶部 tab 切换工作台的两个面，下方是该面的表单与生成栏 */}
        <aside
          ref={builderRef}
          className={cn(
            'inf-builder min-h-0 flex-col overflow-hidden rounded-[var(--inf-radius-panel)] bg-[var(--inf-surface)] md:flex',
            mobileCreating ? 'flex' : 'hidden'
          )}
          aria-label={t('Create')}
        >
          <div className='inf-builder-scroll'>
            <header className='inf-builder-heading'>
              <p>{t('Create your own character')}</p>
              <h1>{t('Character studio')}</h1>
            </header>
            <WorkbenchModeTabs
              value={workbenchMode}
              onChange={onWorkbenchModeChange}
            />
            {workbenchMode === 'image' ? (
              <>
                <CharacterModeSwitch
                  value={imageSubMode}
                  onChange={(next) => {
                    setStylingPickerTarget(null)
                    setImageSubMode(next)
                    if (source === 'explore') {
                      if (next === 'styling' && exploreTab === 'influencers') {
                        onExploreTabChange('styling')
                      } else if (
                        next === 'design' &&
                        exploreTab === 'styling'
                      ) {
                        onExploreTabChange('influencers')
                      }
                    }
                  }}
                />
                {imageSubMode === 'styling' ? stylingControls : builderControls}
              </>
            ) : null}
            <div hidden={workbenchMode !== 'video'}>
              <MotionPanel
                assetsRef={assetsRef}
                isGuest={isGuest}
                motion={motion}
                submitting={motionSubmit.submitting}
                toolHandoff={toolHandoff}
                onPreviewVideo={onPreviewVideo}
                onPreviewImage={onPreviewImage}
                onBeforeVideoPick={() => {
                  if (!isGuest) return true
                  requireLogin('generate', currentDraft(), () => {})
                  return false
                }}
                onBeforeImagePick={beforeMotionImagePick}
              />
            </div>
            {workbenchMode === 'upscale' ? (
              <UpscalePanel
                assetsRef={upscaleAssetsRef}
                isGuest={isGuest}
                upscale={upscale}
                submitting={upscaleSubmit.submitting || submissionBusy}
                onPreviewImage={onPreviewImage}
                onPreviewVideo={onPreviewVideo}
                onBeforePick={() => {
                  if (!isGuest) return true
                  requireLogin('generate', currentDraft(), () => {})
                  return false
                }}
              />
            ) : null}
          </div>
          {activeFooter}
        </aside>

        {/* 右侧卡片：顶部固定模型配置作为卡片页眉，下方画廊独立滚动 */}
        <section
          aria-label={t(source === 'history' ? 'History' : 'Explore')}
          className={cn(
            'inf-browser min-h-0 flex-col overflow-hidden rounded-[var(--inf-radius-panel)] border border-[var(--inf-line)] bg-[var(--inf-surface)] md:flex',
            mobileCreating ? 'hidden' : 'flex'
          )}
        >
          {/* 模型配置：卡片页眉，始终固定在容器顶部，收成一颗按钮，点击才展开配置面板 */}
          <div className='flex flex-wrap items-center justify-between gap-2 px-4 py-3'>
            <div className='hidden min-w-0 flex-wrap items-center gap-2 md:flex'>
              {/* 灵感库 / 历史记录：默认落在灵感库，首次访问即可一键套用现成形象 */}
              <SourceTabs value={source} onChange={onSourceChange} />
            </div>

            <h2 className='text-base font-semibold md:hidden'>
              {t(source === 'history' ? 'History' : 'Explore')}
            </h2>
          </div>

          {/* 滚动区：仅此区域滚动，页眉保持不动 */}
          <div
            className={cn(
              'min-h-0 flex-1 overflow-y-auto overscroll-contain px-3 pb-4',
              source === 'history' && 'inf-history-viewport'
            )}
          >
            {rightContent}
          </div>
        </section>

        {workbenchMode === 'image' && imageSubMode === 'design' ? (
          <BuilderReferencePicker
            open={builderPickerOpen}
            anchorRef={builderRef}
            selectedUrl={builder.state.imageUrl || undefined}
            uploadedCharacters={uploadLibrary.images.map((item) => ({
              url: item.url,
              fileName: item.fileName,
            }))}
            historyItems={historyQ.items}
            busy={referenceBusy}
            hasMore={historyQ.hasMore}
            isFetchingMore={historyQ.isFetchingMore}
            loadMoreFailed={historyQ.loadMoreFailed}
            onLoadMore={historyQ.loadMore}
            onClose={() => setBuilderPickerOpen(false)}
            onUploadFile={(file) => {
              if (!referenceBusy) void builder.pickImage(file)
            }}
            onSelectUrl={(url) => {
              if (!referenceBusy) builder.setImageUrl(url)
            }}
            onPreviewImage={onPreviewImage}
          />
        ) : null}

        {workbenchMode === 'image' && imageSubMode === 'styling' ? (
          <StylingReferencePicker
            target={stylingPickerTarget}
            anchorRef={stylingAssetsRef}
            onClose={() => setStylingPickerTarget(null)}
            selectedUrls={stylingPickerSelectedUrls}
            uploadedCharacters={uploadLibrary.images.map((item) => ({
              url: item.url,
              fileName: item.fileName,
            }))}
            pendingUploads={stylingUploader.uploads}
            historyItems={historyQ.items}
            hasMore={historyQ.hasMore}
            isFetchingMore={historyQ.isFetchingMore}
            loadMoreFailed={historyQ.loadMoreFailed}
            onLoadMore={historyQ.loadMore}
            onUploadFiles={(files) => {
              if (isGuest) {
                requireLogin('generate', currentDraft(), () => {})
                return
              }
              void stylingUploader.pickFiles(files)
            }}
            onRetryUpload={(id) => void stylingUploader.retry(id)}
            onDismissUpload={stylingUploader.dismiss}
            onSelectSubject={(url, title, source = 'upload', pin) =>
              styling.addSubjectImages([{ url, title, source, pin }])
            }
            onRemoveSubject={styling.removeSubjectImage}
            onPreviewImage={onPreviewImage}
            onSelectSlotTemplate={(slot, selection) =>
              styling.setReference(slot, {
                slot,
                template_id: selection.id,
                revision: selection.revision,
                variant: selection.variant,
                url: selection.url,
                thumbUrl: selection.thumbUrl,
                title: selection.title,
              })
            }
            onSelectSlotUpload={(slot, ref) => styling.setReference(slot, ref)}
          />
        ) : null}

        {/* 角色素材选择面板（位于上传器外侧靠右） */}
        {workbenchMode === 'video' && (
          <CharacterPickerPanel
            anchorRef={assetsRef}
            open={motion.characterPickerOpen}
            onClose={motion.closeCharacterPicker}
            characters={motion.characters}
            max={
              motion.mode === 'recreate'
                ? RECREATE_MAX_IMAGES
                : MOTION_MAX_IMAGES
            }
            uploadedCharacters={motion.uploadedCharacters}
            uploads={motion.characterUploads}
            historyItems={historyQ.items}
            busy={submissionBusy}
            hasMore={historyQ.hasMore}
            isFetchingMore={historyQ.isFetchingMore}
            loadMoreFailed={historyQ.loadMoreFailed}
            onLoadMore={historyQ.loadMore}
            onUploadFiles={(files) => {
              if (!beforeMotionImagePick()) return
              void motion.pickCharacters(files)
            }}
            onRetryUpload={(id) => void motion.retryCharacterUpload(id)}
            onDismissUpload={motion.dismissCharacterUpload}
            onToggleUrl={motion.toggleCharacter}
            onPreviewImage={onPreviewImage}
            enableCloudTemplates
          />
        )}
        {workbenchMode === 'video' && (
          <VideoPickerPanel
            anchorRef={assetsRef}
            open={motion.videoPickerOpen}
            onClose={motion.closeVideoPicker}
            enableCloudTemplates
            onSelectTemplateVideo={onSelectVideoTemplate}
            historyItems={historyQ.items.filter(
              (task) =>
                !hiddenIds.has(task.task_id) &&
                referenceVideoCandidate(task) !== null
            )}
            selectedTaskId={
              motion.video?.kind === 'remote' ? motion.video.taskId : undefined
            }
            selectedVideoUrl={
              motion.video?.kind === 'remote'
                ? motion.video.previewUrl
                : undefined
            }
            selectedArtifactKey={
              motion.video?.kind === 'remote'
                ? motion.video.artifactKey
                : undefined
            }
            uploadedVideos={motion.uploadedVideos}
            selectedUploadUrl={
              motion.video?.kind === 'upload' ? motion.video.url : undefined
            }
            onSelectUpload={(source) => {
              if (
                motion.video?.kind === 'upload' &&
                motion.video.url === source.url
              ) {
                motion.clearVideo()
              } else {
                motion.selectUploadedVideo(source)
              }
            }}
            preparationPhase={motion.videoPreparationPhase}
            preparationSource={motion.videoPreparationSource}
            downloadProgress={motion.videoDownloadProgress}
            uploadProgress={motion.videoUploadProgress}
            preparingTaskId={motion.preparingTaskId}
            busy={motion.videoPreparing || motionSubmit.submitting}
            isInitialLoading={historyQ.isInitialLoading}
            error={historyQ.error}
            hasMore={historyQ.hasMore}
            isFetchingMore={historyQ.isFetchingMore}
            loadMoreFailed={historyQ.loadMoreFailed}
            onLoadMore={historyQ.loadMore}
            onRetry={() => void historyQ.retry?.()}
            onPreviewVideo={onPreviewVideo}
            onUploadFile={async (file) => {
              await motion.pickVideo(file)
            }}
            onExtractLink={(rawInput) =>
              motion.pickVideoFromUrl(rawInput, {
                onInsufficientBalance: openVideoPaywall,
              })
            }
            onCancelPreparation={motion.cancelVideoSelection}
            onSelectTask={(task) => {
              if (
                motion.video?.kind === 'remote' &&
                motion.video.taskId === task.task_id &&
                motion.video.artifactKey ===
                  referenceVideoCandidate(task)?.artifactKey
              ) {
                motion.clearVideo()
              } else {
                void motion.pickHistoryVideo(task)
              }
            }}
          />
        )}
        {workbenchMode === 'upscale' && (
          <CharacterPickerPanel
            anchorRef={upscaleAssetsRef}
            open={upscale.imagePickerOpen}
            onClose={upscale.closeImagePicker}
            characters={upscale.imageSlotCharacters}
            max={upscale.activeImageModel.max_images}
            accept={imageUpscaleAccept(upscale.activeImageModel.id)}
            multiple={upscale.activeImageModel.max_images > 1}
            description={
              upscale.activeImageModel.max_images <= 1
                ? t('Select an image to upscale')
                : t('Select up to {{count}} images to upscale', {
                    count: upscale.activeImageModel.max_images,
                  })
            }
            uploadedCharacters={upscale.uploadedImages}
            uploads={upscale.imageUploads}
            historyItems={historyQ.items}
            busy={submissionBusy || upscale.imageUploading}
            hasMore={historyQ.hasMore}
            isFetchingMore={historyQ.isFetchingMore}
            loadMoreFailed={historyQ.loadMoreFailed}
            onLoadMore={historyQ.loadMore}
            onUploadFiles={(files) => {
              if (isGuest) {
                requireLogin('generate', currentDraft(), () => {})
                return
              }
              void upscale.pickImageFiles(files)
            }}
            onRetryUpload={(id) => void upscale.retryImageUpload(id)}
            onDismissUpload={upscale.dismissImageUpload}
            onToggleUrl={upscale.toggleImageSource}
            onSelectHistoryTask={upscale.selectHistoryImageTask}
            onPreviewImage={onPreviewImage}
          />
        )}
        {workbenchMode === 'upscale' && (
          <VideoPickerPanel
            anchorRef={upscaleAssetsRef}
            open={upscale.videoPickerOpen}
            onClose={upscale.closeVideoPicker}
            accept={videoUpscaleAccept(
              upscale.options.upscale.video.containers
            )}
            historyItems={historyQ.items.filter(
              (task) =>
                !hiddenIds.has(task.task_id) &&
                referenceVideoCandidate(task) !== null
            )}
            selectedTaskId={
              upscale.videoSource?.kind === 'history'
                ? upscale.videoSource.taskId
                : undefined
            }
            selectedVideoUrl={
              upscale.videoSource?.kind === 'history'
                ? upscale.videoSource.previewUrl
                : undefined
            }
            uploadedVideos={upscale.uploadedVideos}
            selectedUploadUrl={
              upscale.videoSource?.kind === 'upload'
                ? upscale.videoSource.url
                : undefined
            }
            onSelectUpload={(source) => {
              if (
                upscale.videoSource?.kind === 'upload' &&
                upscale.videoSource.url === source.url
              ) {
                upscale.clearVideo()
              } else {
                upscale.selectUploadedVideo(source)
              }
            }}
            preparationPhase={upscale.videoUploading ? 'uploading' : null}
            uploadProgress={upscale.videoUploadProgress}
            busy={
              upscale.videoUploading ||
              upscaleSubmit.submitting ||
              submissionBusy
            }
            isInitialLoading={historyQ.isInitialLoading}
            error={historyQ.error}
            hasMore={historyQ.hasMore}
            isFetchingMore={historyQ.isFetchingMore}
            loadMoreFailed={historyQ.loadMoreFailed}
            onLoadMore={historyQ.loadMore}
            onRetry={() => void historyQ.retry?.()}
            onPreviewVideo={onPreviewVideo}
            onUploadFile={upscale.pickVideoFile}
            onSelectTask={(task) => {
              if (
                upscale.videoSource?.kind === 'history' &&
                upscale.videoSource.taskId === task.task_id
              ) {
                upscale.clearVideo()
              } else {
                upscale.selectHistoryVideoTask(task)
              }
            }}
          />
        )}
      </div>

      <nav
        aria-label={t('Workspace')}
        className='inf-mobile-nav grid shrink-0 grid-cols-3 gap-2 border-t border-[var(--inf-line)] bg-[var(--inf-surface)] px-3 pt-2 md:hidden'
      >
        {[
          {
            id: 'create',
            label: t('Create'),
            icon: Plus,
            active: mobileCreating,
          },
          {
            id: 'explore',
            label: t('Explore'),
            icon: Compass,
            active: !mobileCreating && source === 'explore',
          },
          {
            id: 'history',
            label: t('History'),
            icon: History,
            active: !mobileCreating && source === 'history',
          },
        ].map((item) => (
          <Button
            key={item.id}
            variant='ghost'
            aria-pressed={item.active}
            className={cn(
              'h-12 flex-col gap-1 rounded-lg text-xs',
              item.active
                ? 'bg-[var(--inf-surface-2)] text-[var(--inf-txt)]'
                : 'text-[var(--inf-txt-3)]'
            )}
            onClick={() => {
              if (item.id !== 'create') {
                motion.closeVideoPicker()
                motion.closeCharacterPicker()
                setStylingPickerTarget(null)
                upscale.closePickers()
              }
              setMobileCreating(item.id === 'create')
              if (item.id === 'explore' || item.id === 'history') {
                onSourceChange(item.id)
              }
            }}
          >
            <item.icon className='size-4' aria-hidden='true' />
            {item.label}
          </Button>
        ))}
      </nav>

      {/* 灵感预设预览：大图 + 参数摘要 + 一键套用到左侧面板 */}
      <PresetPreviewDialog
        preset={previewPreset}
        taxonomy={taxonomy}
        onClose={() => setPreviewPreset(null)}
        onApply={onApplyPreset}
        isAdmin={isAdmin}
        onRemove={(preset) => {
          void onRemovePreset(preset)
        }}
      />

      {/* 动作预设预览：视频自动播放 + 一键套用到视频表单 */}
      <MotionPresetDialog
        preset={previewMotion}
        applyBlockedReason={
          previewMotion ? (motionApplyBlockedReason(previewMotion) ?? '') : ''
        }
        onClose={() => {
          if (applyingCatalogMotion.current) {
            motionApplyRequest.current += 1
            applyingCatalogMotion.current = false
            motion.cancelVideoSelection()
          }
          setPreviewMotion(null)
        }}
        onApply={onApplyMotion}
      />

      {viewStack.length > 0 && (
        <HistoryPreviewDialog
          stack={viewStack}
          taxonomy={taxonomy}
          stylingTaxonomy={stylingTaxonomy}
          onClose={closePreview}
          onBack={onPreviewBack}
          onOpenReference={onOpenReference}
          taskActions={(viewTask) => ({
            onReloadPreview: () => {
              void historyQ.retry?.()
            },
            onRegenerate,
            onRestyleResult,
            onTopUp: onTopUpTask,
            onTurnToMotion,
            turnToMotionDisabledReason: turnToMotionDisabledReason(viewTask),
            onUpscale: onUpscaleTask,
            upscaleDisabledReason: upscaleTaskDisabledReason(viewTask),
            onDelete,
            deleteDisabledReason: hasActiveMultiView(taskKey(viewTask))
              ? t('Remove after the multi-view generation finishes')
              : undefined,
            multiViewDisabledReason: hasActiveMultiView(taskKey(viewTask))
              ? t(
                  'A multi-view generation is already queued for this character'
                )
              : multiViewDisabledReason,
            onGenerateMultiView: (task) => {
              void onGenerateMultiView(task).then((accepted) => {
                if (accepted) setViewTask(null)
              })
            },
            onPublish:
              isAdmin &&
              taskKind(viewTask) === 'sheet' &&
              isSuccessStatus(viewTask)
                ? setPublishTask
                : undefined,
            onSaveToDesktopAssets:
              desktopBridge &&
              ['sheet', 'multiview', 'styling'].includes(taskKind(viewTask))
                ? (task) => {
                    void onSaveToDesktopAssets(task)
                  }
                : undefined,
            onSendToChat: desktopBridge
              ? (task) => {
                  void onSendToChat(task)
                }
              : undefined,
          })}
          referenceActions={{
            onUseImage: (url, fileName) => {
              if (referenceImageDisabledReason(url)) return
              motion.addCharacter({ url, fileName })
              showVideoForm()
            },
            useImageDisabledReason: referenceImageDisabledReason,
            onUseVideo: (entry) => {
              if (motion.videoPreparing || motionSubmit.submitting) return
              motion.selectUploadedVideo({
                kind: 'upload',
                url: entry.record.url,
                fileName: entry.record.fileName,
                metadata: entry.record.metadata,
              })
              showVideoForm()
            },
            useVideoDisabledReason:
              motion.videoPreparing || motionSubmit.submitting
                ? t('Wait for the current upload or submission to finish')
                : undefined,
          }}
        />
      )}

      {/* 发布到灵感库：把角色主图（与多视角设定板）连同任务参数一并入库 */}
      <PublishPresetDialog
        open={publishTask !== null}
        onOpenChange={(open) => {
          if (!open) setPublishTask(null)
        }}
        task={publishTask}
        child={publishChild}
        onSubmit={onPublishSubmit}
        submitting={publishing}
      />
      {/* 多视角放大浏览：下载 / 删除 / 重新生成 */}
      <MultiViewDialog
        open={multiViewParent !== null}
        onOpenChange={(open) => {
          if (!open) setMultiViewParent(null)
        }}
        task={multiViewChild}
        regenerating={
          generationBusy ||
          (multiViewParent !== null &&
            hasActiveMultiView(taskKey(multiViewParent)))
        }
        disabledReason={multiViewDisabledReason}
        onRegenerate={onRegenerateMultiView}
        onTopUp={() => {
          if (multiViewChild && multiViewParent) {
            onTopUpTask(multiViewChild, multiViewParent)
          }
        }}
        onDelete={onDeleteMultiView}
      />

      {/* 余额不足：全屏订阅接管。草稿留在内存，支付成功后自动继续这次生成 */}
      <SubscribePaywall
        key={paywall?.id}
        open={paywall !== null}
        requiredCredits={paywallTarget?.required ?? null}
        origin={paywallTarget?.origin ?? 'image'}
        modelName={
          paywallTarget?.generation &&
          paywallTarget.generation.origin !== 'video'
            ? paywallTarget.generation.body.model
            : null
        }
        resumeGeneration={Boolean(paywallTarget?.generation)}
        onClose={closePaywall}
        checkResume={checkResumeAfterPayment}
        onSubscribed={handleSubscribed}
      />

      {/* 游客写操作统一收口：快照已选参数后引导登录，回跳恢复原样 */}
      <LoginGateDialog
        open={loginGate.gateOpen}
        onOpenChange={loginGate.onGateOpenChange}
        hasDraft={
          totalSelected(builder.state.selection) > 0 || !!builder.state.imageUrl
        }
      />
    </div>
  )
}
