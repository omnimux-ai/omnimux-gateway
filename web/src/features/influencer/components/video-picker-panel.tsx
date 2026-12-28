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
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { Link2, Loader2, Search, X } from 'lucide-react'
import { useMemo, useRef, useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { fetchExploreCatalog, fetchExploreFeed } from '../api'
import { useAutoLoadMore } from '../hooks/use-auto-load-more'
import { useUploadThumbnails } from '../hooks/use-upload-thumbnails'
import {
  formatVideoLinkStageLabel,
  type VideoPreparationPhase,
  type VideoPreparationSource,
} from '../hooks/use-video-reference-selection'
import { toastInfluencerError } from '../lib/error-copy'
import { taskVideoUrl } from '../lib/history'
import { referenceVideoCandidate, taskTitle } from '../lib/reference-candidates'
import type {
  MotionExplorePreset,
  MotionVideoSource,
  TaskRecord,
} from '../types'
import { PickerMediaCard } from './picker-media-card'
import {
  ReferencePickerTabs,
  ReferenceUploadCard,
  type ReferenceFilter,
} from './reference-picker-controls'
import { ReferencePickerShell } from './reference-picker-shell'
import { SegmentedToggle } from './segmented-toggle'

const EMPTY_UPLOADS: Extract<MotionVideoSource, { kind: 'upload' }>[] = []

interface VideoPickerPanelProps {
  open: boolean
  anchorRef?: RefObject<HTMLElement | null>
  onClose: () => void
  historyItems: TaskRecord[]
  uploadedVideos?: Extract<MotionVideoSource, { kind: 'upload' }>[]
  onSelectUpload?: (
    source: Extract<MotionVideoSource, { kind: 'upload' }>
  ) => void
  selectedUploadUrl?: string
  selectedTaskId?: string
  selectedVideoUrl?: string
  selectedArtifactKey?: string
  preparationPhase?: VideoPreparationPhase | null
  preparationSource?: VideoPreparationSource | null
  downloadProgress?: number
  uploadProgress?: number
  busy?: boolean
  preparingTaskId?: string
  isInitialLoading?: boolean
  error?: unknown
  hasMore?: boolean
  isFetchingMore?: boolean
  loadMoreFailed?: boolean
  onLoadMore: () => void
  onRetry?: () => void
  onUploadFile: (file: File) => Promise<void>
  onExtractLink?: (rawInput: string) => Promise<boolean>
  onCancelPreparation?: () => void
  onSelectTask: (task: TaskRecord) => void
  /** Opens the shared playback window; the picker itself never plays media. */
  onPreviewVideo: (url: string) => void
  /** Optional custom accept filter (defaults to MP4/MOV). */
  accept?: string
  /** Enables the cloud video templates tab alongside personal uploads/history. */
  enableCloudTemplates?: boolean
  /** Invoked when picking a cloud template video from the Reference templates tab. */
  onSelectTemplateVideo?: (preset: MotionExplorePreset) => void | Promise<unknown>
}

/** Receives eligible history from the parent; selection is committed by its callback. */
export function VideoPickerPanel(props: VideoPickerPanelProps) {
  return props.open ? <VideoPickerContent {...props} /> : null
}

function formatDuration(seconds: number | undefined): string | undefined {
  if (!Number.isFinite(seconds) || !seconds || seconds <= 0) return undefined
  const total = Math.round(seconds)
  const minutes = Math.floor(total / 60)
  const rest = total % 60
  return `${minutes}:${String(rest).padStart(2, '0')}`
}

function linkProgressPercent(
  phase: VideoPreparationPhase | null | undefined,
  downloadProgress: number | undefined,
  uploadProgress: number | undefined
): number {
  if (phase === 'downloading') {
    const pct =
      downloadProgress !== undefined
        ? Math.min(100, Math.max(0, downloadProgress))
        : 0
    return Math.round(20 + pct * 0.45)
  }
  if (phase === 'reading' || phase === 'checking') return 72
  if (phase === 'uploading') {
    const pct =
      uploadProgress !== undefined
        ? Math.min(100, Math.max(0, uploadProgress))
        : 0
    return Math.round(75 + pct * 0.25)
  }
  return 20
}

function VideoPickerContent(props: VideoPickerPanelProps) {
  const { t } = useTranslation()
  const fileInputRef = useRef<HTMLInputElement>(null)
  const gridRef = useRef<HTMLDivElement>(null)
  const [filter, setFilter] = useState<ReferenceFilter>('all')
  const [sourceTab, setSourceTab] = useState<'assets' | 'templates'>('assets')
  const [templateCat, setTemplateCat] = useState('recommended')
  const [templateSearch, setTemplateSearch] = useState('')
  const [linkInput, setLinkInput] = useState('')
  const ownerId = useAuthStore((state) => state.auth.user?.id)
  const showTemplatesTab =
    Boolean(props.enableCloudTemplates) && sourceTab === 'templates'
  const uploads = useMemo(
    () =>
      filter === 'generated'
        ? EMPTY_UPLOADS
        : (props.uploadedVideos ?? EMPTY_UPLOADS),
    [filter, props.uploadedVideos]
  )
  const uploadUrls = useMemo(
    () => uploads.map((source) => source.url),
    [uploads]
  )
  const uploadPosters = useUploadThumbnails(ownerId, uploadUrls)
  const history = filter === 'uploaded' ? [] : props.historyItems
  const isLinkBusy = Boolean(props.busy && props.preparationSource === 'link')
  let uploadStatus: string | undefined
  if (
    props.preparationPhase &&
    !props.preparingTaskId &&
    props.preparationSource !== 'link'
  ) {
    if (props.preparationPhase === 'reading') {
      uploadStatus = t('Reading reference video…')
    } else if (props.preparationPhase === 'checking') {
      uploadStatus = t('Checking reference video…')
    } else if (props.preparationPhase === 'uploading') {
      uploadStatus = t('Uploading reference video…')
    }
  }
  const linkStageLabel = formatVideoLinkStageLabel(
    t,
    props.preparationPhase,
    props.downloadProgress,
    props.uploadProgress
  )
  const linkProgress = linkProgressPercent(
    props.preparationPhase,
    props.downloadProgress,
    props.uploadProgress
  )
  const canAutoLoad =
    filter !== 'uploaded' && Boolean(props.hasMore) && !props.isFetchingMore
  const sentinelRef = useAutoLoadMore({
    enabled: props.open && canAutoLoad,
    rootRef: gridRef,
    onLoadMore: props.onLoadMore,
  })

  const upload = (files: FileList | File[]) => {
    if (props.busy || files.length === 0) return
    if (files.length !== 1) {
      toast.error(t('Choose one video at a time'))
      return
    }
    void props
      .onUploadFile(files[0])
      .catch((failure) =>
        toastInfluencerError(t, failure, 'Could not prepare video')
      )
  }
  const submitLink = async () => {
    const trimmed = linkInput.trim()
    if (!props.onExtractLink || props.busy || !trimmed) return
    const accepted = await props.onExtractLink(trimmed)
    if (accepted) setLinkInput('')
  }
  if (!props.open) return null
  return (
    <ReferencePickerShell
      anchorRef={props.anchorRef}
      open
      onClose={props.onClose}
      wide={showTemplatesTab}
      busy={props.busy}
      hideBusyStatus
      headerContent={
        props.enableCloudTemplates ? (
          <div className='inf-picker-head-group'>
            <h3>{t('Select reference videos')}</h3>
            <SegmentedToggle
              value={sourceTab}
              onChange={setSourceTab}
              ariaLabel={t('Source')}
              options={[
                { value: 'assets', label: t('My assets') },
                { value: 'templates', label: t('Reference templates') },
              ]}
              className='inf-pill'
            />
            {sourceTab === 'assets' ? (
              <ReferencePickerTabs value={filter} onChange={setFilter} />
            ) : null}
          </div>
        ) : (
          <ReferencePickerTabs value={filter} onChange={setFilter} />
        )
      }
      title={t('Select reference videos')}
      onDrop={(event) => {
        event.preventDefault()
        if (!showTemplatesTab) upload(event.dataTransfer.files)
      }}
    >
      <input
        ref={fileInputRef}
        type='file'
        accept={props.accept ?? 'video/mp4,video/quicktime,.mp4,.mov'}
        className='hidden'
        aria-hidden='true'
        tabIndex={-1}
        disabled={props.busy}
        onChange={(event) => {
          if (event.target.files) upload(event.target.files)
          event.target.value = ''
        }}
      />
      {showTemplatesTab ? (
        <CloudVideoTemplateBrowser
          category={templateCat}
          onCategoryChange={setTemplateCat}
          search={templateSearch}
          onSearchChange={setTemplateSearch}
          selectedVideoUrl={props.selectedVideoUrl}
          busy={props.busy}
          onSelectTemplate={(preset) => {
            void props.onSelectTemplateVideo?.(preset)
            props.onClose()
          }}
          onPreviewVideo={props.onPreviewVideo}
        />
      ) : (
        <>
          {props.onExtractLink ? (
        <form
          className='inf-video-link-bar'
          onSubmit={(event) => {
            event.preventDefault()
            void submitLink()
          }}
        >
          <Link2 className='inf-video-link-icon size-4' aria-hidden='true' />
          <Input
            type='text'
            value={linkInput}
            onChange={(event) => setLinkInput(event.target.value)}
            placeholder={t('Paste video link or share text')}
            aria-label={t('Paste video link or share text')}
            disabled={props.busy}
            className='inf-video-link-input'
          />
          {linkInput.length > 0 && !props.busy ? (
            <Button
              type='button'
              variant='ghost'
              size='icon'
              className='inf-video-link-clear'
              aria-label={t('Clear link')}
              onClick={() => setLinkInput('')}
            >
              <X className='size-3.5' aria-hidden='true' />
            </Button>
          ) : null}
          {isLinkBusy ? (
            <>
              <Button
                type='button'
                variant='ghost'
                disabled
                className='inf-video-link-submit is-busy'
              >
                <Loader2
                  className='size-3.5 animate-spin'
                  aria-hidden='true'
                />
                <span role='status'>{linkStageLabel}</span>
              </Button>
              {props.onCancelPreparation ? (
                <Button
                  type='button'
                  variant='ghost'
                  size='icon'
                  className='inf-video-link-cancel'
                  aria-label={t('Cancel extraction')}
                  onClick={props.onCancelPreparation}
                >
                  <X className='size-3.5' aria-hidden='true' />
                </Button>
              ) : null}
              <span className='inf-video-link-progress' aria-hidden='true'>
                <i style={{ width: `${linkProgress}%` }} />
              </span>
            </>
          ) : (
            <Button
              type='submit'
              className='inf-video-link-submit'
              disabled={props.busy || !linkInput.trim()}
            >
              {t('Extract')}
            </Button>
          )}
        </form>
      ) : null}
      <div
        ref={gridRef}
        className={
          props.onExtractLink
            ? 'inf-character-grid inf-character-grid-below-bar'
            : 'inf-character-grid'
        }
      >
        <ReferenceUploadCard
          label={t('Upload local video')}
          status={uploadStatus}
          progress={
            props.preparationPhase === 'uploading' &&
            props.preparationSource !== 'link'
              ? props.uploadProgress
              : undefined
          }
          disabled={props.busy}
          onClick={() => {
            setFilter('all')
            fileInputRef.current?.click()
          }}
        />
        {uploads.map((source, index) => (
          <PickerMediaCard
            key={source.url}
            title={source.fileName}
            displaySrc={uploadPosters.get(source.url) ?? null}
            fallbackVideoSrc={source.url}
            kind='video'
            selected={props.selectedUploadUrl === source.url}
            priority={index < 8}
            disabled={props.busy}
            durationLabel={formatDuration(source.metadata?.durationSec)}
            onSelect={() => props.onSelectUpload?.(source)}
            onPreview={() => props.onPreviewVideo(source.url)}
          />
        ))}
        {history.map((task, index) => {
          const candidate = referenceVideoCandidate(task)
          const url = candidate?.previewUrl ?? taskVideoUrl(task)
          if (!url) return null
          const id = task.task_id || String(task.id)
          const title = taskTitle(task) || t('Reference video')
          const selected =
            props.selectedTaskId === id &&
            (props.selectedArtifactKey
              ? props.selectedArtifactKey === candidate?.artifactKey
              : !props.selectedVideoUrl || props.selectedVideoUrl === url)
          return (
            <PickerMediaCard
              key={`${id}:${url}`}
              title={title}
              displaySrc={candidate?.posterUrl ?? null}
              fallbackVideoSrc={url}
              kind='video'
              selected={selected}
              priority={index < 8}
              disabled={props.busy}
              durationLabel={formatDuration(candidate?.metadata?.durationSec)}
              overlay={
                props.preparingTaskId === id ? (
                  <span
                    aria-label={`${t('Preparing reference')}: ${title}`}
                    className='inf-reference-video-preparing'
                  >
                    <Loader2
                      className='size-6 animate-spin'
                      aria-hidden='true'
                    />
                  </span>
                ) : undefined
              }
              onSelect={() => props.onSelectTask(task)}
              onPreview={() => props.onPreviewVideo(url)}
            />
          )
        })}
        {filter !== 'uploaded' && (props.hasMore || props.loadMoreFailed) ? (
          <div ref={sentinelRef} className='inf-picker-sentinel' aria-hidden />
        ) : null}
      </div>
      {filter !== 'uploaded' && props.isInitialLoading && (
        <div role='status' className='inf-reference-picker-state'>
          {t('Loading videos')}
        </div>
      )}
      {filter !== 'uploaded' &&
        !props.isInitialLoading &&
        Boolean(props.error) && (
          <div role='alert' className='inf-reference-picker-state'>
            <span>{t('Could not load videos')}</span>
            {props.onRetry && (
              <Button type='button' variant='ghost' onClick={props.onRetry}>
                {t('Retry')}
              </Button>
            )}
          </div>
        )}
      {filter !== 'uploaded' && props.loadMoreFailed && (
        <div role='alert' className='inf-reference-picker-state'>
          {t('Could not load more videos')}
        </div>
      )}
      {!showTemplatesTab && filter !== 'uploaded' && (props.hasMore || props.loadMoreFailed) && (
        <Button
          type='button'
          variant='ghost'
          className='inf-reference-picker-more'
          disabled={props.isFetchingMore || props.isInitialLoading}
          onClick={props.onLoadMore}
        >
          {props.isFetchingMore && (
            <Loader2 className='size-4 animate-spin' aria-hidden='true' />
          )}
          {props.loadMoreFailed ? t('Retry loading more') : t('Load more')}
        </Button>
      )}
        </>
      )}
    </ReferencePickerShell>
  )
}

function CloudVideoTemplateBrowser(props: {
  category: string
  onCategoryChange: (next: string) => void
  search: string
  onSearchChange: (next: string) => void
  selectedVideoUrl?: string
  busy?: boolean
  onSelectTemplate: (preset: MotionExplorePreset) => void
  onPreviewVideo: (url: string) => void
}) {
  const { t } = useTranslation()
  const feedQ = useInfiniteQuery({
    queryKey: ['influencer-explore-feed-picker', props.category],
    queryFn: ({ pageParam, signal }) =>
      fetchExploreFeed(
        {
          category:
            props.category === 'recommended' || props.category === 'official'
              ? undefined
              : props.category,
          cursor: pageParam || undefined,
          pageSize: 24,
        },
        signal
      ),
    initialPageParam: '',
    getNextPageParam: (lastPage) =>
      lastPage.has_more && lastPage.next_cursor
        ? lastPage.next_cursor
        : undefined,
    enabled: props.category !== 'official',
    staleTime: 5 * 60_000,
    retry: 1,
  })
  const officialQ = useQuery({
    queryKey: ['influencer-explore-official-picker'],
    queryFn: ({ signal }) => fetchExploreCatalog(signal),
    staleTime: 5 * 60_000,
    retry: 1,
  })
  const categories = useMemo(() => {
    const first = feedQ.data?.pages[0]
    const cats = first?.categories ?? []
    return cats.length > 0
      ? cats
      : [{ id: 'recommended', label: t('Recommended') }]
  }, [feedQ.data?.pages, t])
  const videos = useMemo(() => {
    const raw: MotionExplorePreset[] =
      props.category === 'official'
        ? (officialQ.data?.presets ?? [])
        : (feedQ.data?.pages.flatMap((page) => page.items) ?? [])
    const kw = props.search.trim().toLowerCase()
    const seen = new Set<string>()
    return raw.filter((item) => {
      if (!item.id || !item.videoUrl || seen.has(item.id)) return false
      seen.add(item.id)
      if (!kw) return true
      return (
        (item.title || '').toLowerCase().includes(kw) ||
        (item.description || '').toLowerCase().includes(kw)
      )
    })
  }, [feedQ.data?.pages, officialQ.data?.presets, props.category, props.search])

  const loading =
    props.category === 'official' ? officialQ.isLoading : feedQ.isLoading
  const failed =
    props.category === 'official' ? officialQ.isError : feedQ.isError

  return (
    <div className='flex flex-col gap-2.5'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div
          className='flex flex-wrap items-center gap-1.5'
          role='tablist'
          aria-label={t('Category')}
        >
          {categories.map((cat) => {
            const active = props.category === cat.id
            return (
              <button
                key={cat.id}
                type='button'
                role='tab'
                aria-selected={active}
                onClick={() => props.onCategoryChange(cat.id)}
                className={cn(
                  'rounded-full border px-2.5 py-1 text-xs font-medium transition-colors',
                  active
                    ? 'border-primary bg-primary/15 text-foreground'
                    : 'border-border/70 text-muted-foreground hover:text-foreground'
                )}
              >
                {t(cat.label)}
              </button>
            )
          })}
          <button
            type='button'
            role='tab'
            aria-selected={props.category === 'official'}
            onClick={() => props.onCategoryChange('official')}
            className={cn(
              'rounded-full border px-2.5 py-1 text-xs font-medium transition-colors',
              props.category === 'official'
                ? 'border-primary bg-primary/15 text-foreground'
                : 'border-border/70 text-muted-foreground hover:text-foreground'
            )}
          >
            {t('Official presets')}
          </button>
        </div>
        <div className='relative w-full sm:w-44'>
          <Search
            className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2'
            aria-hidden='true'
          />
          <Input
            type='search'
            value={props.search}
            onChange={(event) => props.onSearchChange(event.target.value)}
            placeholder={t('Search templates')}
            aria-label={t('Search templates')}
            className='h-8 pr-7 pl-8 text-xs'
          />
          {props.search ? (
            <button
              type='button'
              aria-label={t('Clear search')}
              onClick={() => props.onSearchChange('')}
              className='text-muted-foreground hover:text-foreground absolute top-1/2 right-2 -translate-y-1/2'
            >
              <X className='size-3.5' aria-hidden='true' />
            </button>
          ) : null}
        </div>
      </div>

      <div className='inf-character-grid'>
        {videos.map((preset, index) => (
          <PickerMediaCard
            key={preset.id}
            title={t(preset.title)}
            displaySrc={preset.thumbPath || null}
            fallbackVideoSrc={preset.videoUrl}
            kind='video'
            selected={props.selectedVideoUrl === preset.videoUrl}
            priority={index < 8}
            disabled={props.busy}
            durationLabel={formatDuration(preset.durationSec)}
            onSelect={() => props.onSelectTemplate(preset)}
            onPreview={() => props.onPreviewVideo(preset.videoUrl)}
          />
        ))}
      </div>

      {loading ? (
        <div role='status' className='inf-reference-picker-state'>
          {t('Loading videos')}
        </div>
      ) : null}

      {failed && videos.length === 0 ? (
        <div role='alert' className='inf-reference-picker-state'>
          <span>{t('Could not load videos')}</span>
          <Button
            type='button'
            variant='ghost'
            onClick={() => {
              if (props.category === 'official') void officialQ.refetch()
              else void feedQ.refetch()
            }}
          >
            {t('Retry')}
          </Button>
        </div>
      ) : null}

      {props.category !== 'official' && feedQ.hasNextPage ? (
        <Button
          type='button'
          variant='ghost'
          className='inf-reference-picker-more'
          disabled={feedQ.isFetchingNextPage}
          onClick={() => void feedQ.fetchNextPage()}
        >
          {feedQ.isFetchingNextPage ? (
            <Loader2 className='size-4 animate-spin' aria-hidden='true' />
          ) : null}
          {t('Load more')}
        </Button>
      ) : null}
    </div>
  )
}
