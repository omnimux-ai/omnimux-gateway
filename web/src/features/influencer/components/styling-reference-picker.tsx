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

import { Loader2, Search, X } from 'lucide-react'
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type FocusEvent,
  type RefObject,
} from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  ReferenceTemplateBrowser,
  useReferenceTemplateShuffleSeed,
  type ReferenceTemplatePin,
  type ReferenceTemplateSelection,
  type ReferenceTemplateSlot,
} from '@/features/reference-templates'
import { useAuthStore } from '@/stores/auth-store'

import { useAutoLoadMore } from '../hooks/use-auto-load-more'
import { useUploadThumbnails } from '../hooks/use-upload-thumbnails'
import {
  taskAbsoluteImageUrl,
  taskCardImageUrl,
  taskImageUrl,
} from '../lib/history'
import { referenceImageTasks } from '../lib/reference-candidates'
import { MAX_STYLING_SUBJECTS, STYLING_REF_LABELS } from '../lib/styling'
import type {
  MotionCharacterSource,
  PendingCharacterUpload,
  StylingRefSlot,
  StylingReferenceMeta,
  TaskRecord,
} from '../types'
import { PendingUploadCard } from './pending-upload-card'
import { PickerMediaCard } from './picker-media-card'
import { ReferenceUploadCard } from './reference-picker-controls'
import { ReferencePickerShell } from './reference-picker-shell'
import { SegmentedToggle } from './segmented-toggle'

const ALLOWED_STYLING_IMAGE_TYPES = new Set([
  'image/png',
  'image/jpeg',
  'image/webp',
])

export type StylingPickerTarget =
  | { kind: 'subject' }
  | { kind: 'slot'; slot: StylingRefSlot }

interface Props {
  target: StylingPickerTarget | null
  anchorRef?: RefObject<HTMLElement | null>
  onClose: () => void
  selectedUrls: string[]
  uploadedCharacters: MotionCharacterSource[]
  pendingUploads: PendingCharacterUpload[]
  historyItems: TaskRecord[]
  hasMore?: boolean
  isFetchingMore?: boolean
  loadMoreFailed?: boolean
  onLoadMore?: () => void
  onUploadFiles: (files: File[]) => void
  onRetryUpload?: (id: string) => void
  onDismissUpload?: (id: string) => void
  onSelectSubject: (
    url: string,
    title?: string,
    source?: 'upload' | 'history' | 'template',
    pin?: ReferenceTemplatePin
  ) => void
  onRemoveSubject?: (url: string) => void
  onPreviewImage?: (url: string) => void
  onSelectSlotTemplate: (
    slot: StylingRefSlot,
    selection: ReferenceTemplateSelection
  ) => void
  onSelectSlotUpload: (slot: StylingRefSlot, ref: StylingReferenceMeta) => void
}

export function StylingReferencePicker(props: Props) {
  const { t } = useTranslation()
  const [sourceTab, setSourceTab] = useState<'assets' | 'templates'>(
    props.target?.kind === 'slot' ? 'templates' : 'assets'
  )
  const [searchOpen, setSearchOpen] = useState(false)
  const [searchText, setSearchText] = useState('')
  const fileRef = useRef<HTMLInputElement>(null)
  const rootRef = useRef<HTMLDivElement>(null)
  const searchWrapRef = useRef<HTMLDivElement>(null)
  const searchTriggerRef = useRef<HTMLButtonElement>(null)
  const searchInputRef = useRef<HTMLInputElement>(null)
  const pendingFocusRef = useRef<'input' | 'trigger' | null>(null)
  const ownerId = useAuthStore((s) => s.auth.user?.id)

  useEffect(() => {
    if (!props.target) return
    setSourceTab(props.target.kind === 'slot' ? 'templates' : 'assets')
    pendingFocusRef.current = null
    setSearchOpen(false)
    setSearchText('')
  }, [props.target])

  const isTemplatesTab = sourceTab === 'templates'
  const headerSearchExpanded = isTemplatesTab && searchOpen

  useLayoutEffect(() => {
    const target = pendingFocusRef.current
    if (!target) return
    pendingFocusRef.current = null
    if (target === 'input' && headerSearchExpanded) {
      searchInputRef.current?.focus({ preventScroll: true })
    } else if (
      target === 'trigger' &&
      isTemplatesTab &&
      !headerSearchExpanded
    ) {
      searchTriggerRef.current?.focus({ preventScroll: true })
    }
  }, [headerSearchExpanded, isTemplatesTab])

  const openSearch = useCallback(() => {
    if (sourceTab !== 'templates') return
    pendingFocusRef.current = 'input'
    setSearchOpen(true)
  }, [sourceTab])

  const collapseSearch = useCallback((restoreFocus: boolean) => {
    pendingFocusRef.current = restoreFocus ? 'trigger' : null
    setSearchOpen(false)
  }, [])

  const handleSourceTabChange = useCallback(
    (next: 'assets' | 'templates') => {
      pendingFocusRef.current = null
      setSourceTab(next)
      if (next !== 'templates') {
        setSearchOpen(false)
      } else if (searchText.trim().length > 0) {
        setSearchOpen(true)
      }
    },
    [searchText]
  )

  const handleSearchBlurCapture = useCallback(
    (event: FocusEvent<HTMLDivElement>) => {
      if (!searchOpen) return
      const nextTarget = event.relatedTarget
      if (
        nextTarget instanceof Node &&
        searchWrapRef.current?.contains(nextTarget)
      ) {
        return
      }
      if (searchText.trim().length === 0) {
        collapseSearch(false)
      }
    },
    [collapseSearch, searchOpen, searchText]
  )

  const open = props.target !== null
  const shuffleSeed = useReferenceTemplateShuffleSeed(open)

  useEffect(() => {
    if (!open || sourceTab !== 'templates') return

    const handlePointerDown = (event: PointerEvent) => {
      if (!searchOpen) return
      const target = event.target
      if (target instanceof Node && searchWrapRef.current?.contains(target)) {
        return
      }
      if (searchText.trim().length === 0) {
        collapseSearch(false)
      }
    }

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && searchOpen) {
        const active = document.activeElement
        const target = event.target
        const insideSearch =
          (active instanceof Node && searchWrapRef.current?.contains(active)) ||
          (target instanceof Node && searchWrapRef.current?.contains(target))
        if (insideSearch) {
          event.preventDefault()
          event.stopPropagation()
          event.stopImmediatePropagation()
          if (searchText.trim().length > 0) {
            setSearchText('')
            searchInputRef.current?.focus({ preventScroll: true })
          } else {
            collapseSearch(true)
          }
          return
        }
      }
      if (event.key !== '/' || event.metaKey || event.ctrlKey || event.altKey) {
        return
      }
      const ownDialog = searchWrapRef.current?.closest(
        '[data-slot="dialog-content"]'
      )
      const openDialogs = document.querySelectorAll(
        '[data-slot="dialog-content"][data-open]'
      )
      for (const dlg of openDialogs) {
        if (dlg !== ownDialog) return
      }
      const target = event.target
      if (
        target instanceof HTMLElement &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.isContentEditable)
      ) {
        return
      }
      event.preventDefault()
      openSearch()
    }

    document.addEventListener('pointerdown', handlePointerDown, true)
    window.addEventListener('keydown', handleKeyDown, true)
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown, true)
      window.removeEventListener('keydown', handleKeyDown, true)
    }
  }, [collapseSearch, open, openSearch, searchOpen, searchText, sourceTab])

  const imageHistory = referenceImageTasks(props.historyItems).filter(
    (record) => Boolean(taskAbsoluteImageUrl(record))
  )

  const uploadThumbnails = useUploadThumbnails(
    ownerId,
    props.target && sourceTab === 'assets'
      ? props.uploadedCharacters.map((item) => item.url)
      : []
  )
  const sentinelRef = useAutoLoadMore({
    enabled: Boolean(
      props.target &&
      sourceTab === 'assets' &&
      props.hasMore &&
      !props.isFetchingMore
    ),
    rootRef,
    onLoadMore: () => props.onLoadMore?.(),
  })

  const templateSlot: ReferenceTemplateSlot =
    props.target?.kind === 'slot' ? props.target.slot : 'portrait'
  const hasSearchQuery = searchText.trim().length > 0
  const title =
    props.target?.kind === 'slot'
      ? t(STYLING_REF_LABELS[props.target.slot])
      : t('Character reference')

  const isSubjectTarget = props.target?.kind === 'subject'
  const atSubjectLimit = props.selectedUrls.length >= MAX_STYLING_SUBJECTS
  const uploadDisabled = isSubjectTarget && atSubjectLimit

  const selectSubject = (
    url: string,
    label?: string,
    source: 'upload' | 'history' | 'template' = 'upload',
    pin?: ReferenceTemplatePin
  ) => {
    if (props.selectedUrls.includes(url)) {
      props.onRemoveSubject?.(url)
      return
    }
    if (props.selectedUrls.length >= MAX_STYLING_SUBJECTS) return
    const nextCount = props.selectedUrls.length + 1
    if (pin) {
      props.onSelectSubject(url, label, source, pin)
    } else {
      props.onSelectSubject(url, label, source)
    }
    if (nextCount >= MAX_STYLING_SUBJECTS) {
      props.onClose()
    }
  }

  const handleChooseUrl = (
    url: string,
    label?: string,
    source: 'upload' | 'history' = 'upload'
  ) => {
    if (!props.target) return
    if (props.target.kind === 'subject') {
      selectSubject(url, label, source)
      return
    }
    props.onSelectSlotUpload(props.target.slot, {
      slot: props.target.slot,
      url,
      title: label,
    })
    props.onClose()
  }

  return (
    <ReferencePickerShell
      open={open}
      anchorRef={props.anchorRef}
      title={title}
      wide
      busy={props.pendingUploads.some((item) => item.status === 'uploading')}
      headerSearchOpen={headerSearchExpanded}
      onClose={props.onClose}
      onDrop={(event) => {
        event.preventDefault()
        if (sourceTab !== 'assets' || uploadDisabled) return
        const files = [...(event.dataTransfer?.files ?? [])].filter((file) =>
          ALLOWED_STYLING_IMAGE_TYPES.has(file.type)
        )
        if (files.length) props.onUploadFiles(files)
      }}
      headerContent={
        <div className='inf-picker-head-group'>
          <h3>{title}</h3>
          {isSubjectTarget ? (
            <span
              className={
                props.selectedUrls.length > 0
                  ? 'inf-picker-count inf-picker-count-active'
                  : 'inf-picker-count'
              }
            >
              {props.selectedUrls.length}/{MAX_STYLING_SUBJECTS}
            </span>
          ) : null}
          <SegmentedToggle
            value={sourceTab}
            onChange={handleSourceTabChange}
            ariaLabel={t('Source')}
            options={[
              { value: 'assets', label: t('My assets') },
              { value: 'templates', label: t('Reference templates') },
            ]}
            className='inf-pill'
          />
        </div>
      }
      headerActions={
        <div
          ref={searchWrapRef}
          className='inf-header-search'
          data-open={headerSearchExpanded ? 'true' : 'false'}
          data-has-query={hasSearchQuery ? 'true' : 'false'}
          data-hidden={isTemplatesTab ? 'false' : 'true'}
          aria-hidden={!isTemplatesTab || undefined}
          inert={!isTemplatesTab}
          onBlurCapture={handleSearchBlurCapture}
        >
          <button
            ref={searchTriggerRef}
            type='button'
            className='inf-header-search-trigger'
            aria-label={t('Search templates')}
            aria-expanded={headerSearchExpanded}
            aria-hidden={headerSearchExpanded || !isTemplatesTab || undefined}
            inert={headerSearchExpanded || !isTemplatesTab}
            tabIndex={isTemplatesTab && !headerSearchExpanded ? 0 : -1}
            onClick={openSearch}
          />
          <span className='inf-header-search-icon' aria-hidden='true'>
            <Search className='size-4' />
          </span>
          <div
            className='inf-header-search-pill'
            aria-hidden={!headerSearchExpanded || undefined}
            inert={!headerSearchExpanded}
          >
            <input
              ref={searchInputRef}
              type='search'
              value={searchText}
              onChange={(event) => setSearchText(event.target.value)}
              placeholder={t('Search templates')}
              aria-label={t('Search templates')}
              tabIndex={headerSearchExpanded ? 0 : -1}
              className='inf-header-search-input'
            />
            <button
              type='button'
              className='inf-header-search-clear'
              aria-label={t('Clear search')}
              aria-hidden={
                !headerSearchExpanded || !hasSearchQuery || undefined
              }
              inert={!headerSearchExpanded || !hasSearchQuery}
              tabIndex={headerSearchExpanded && hasSearchQuery ? 0 : -1}
              onClick={() => {
                setSearchText('')
                setSearchOpen(true)
                searchInputRef.current?.focus({ preventScroll: true })
              }}
            >
              <X className='size-3.5' aria-hidden='true' />
            </button>
          </div>
        </div>
      }
    >
      <input
        ref={fileRef}
        type='file'
        accept='image/png,image/jpeg,image/webp'
        multiple={props.target?.kind === 'subject'}
        disabled={uploadDisabled}
        className='sr-only'
        aria-label={t('Upload image')}
        onChange={(event) => {
          const files = [...(event.currentTarget.files ?? [])]
          event.currentTarget.value = ''
          if (files.length) props.onUploadFiles(files)
        }}
      />

      {sourceTab === 'templates' ? (
        <ReferenceTemplateBrowser
          slot={templateSlot}
          shuffleSeed={shuffleSeed}
          selectedUrls={props.selectedUrls}
          searchQuery={searchText}
          hideSearchInput
          onSearchReset={() => setSearchText('')}
          compact
          onSelect={(selection) => {
            if (!props.target) return
            if (props.target.kind === 'subject') {
              selectSubject(selection.url, selection.title, 'template', {
                asset_id: selection.id,
                revision: selection.revision,
                variant: selection.variant,
                usage: 'portrait',
              })
              return
            }
            props.onSelectSlotTemplate(props.target.slot, selection)
            props.onClose()
          }}
        />
      ) : (
        <>
          <div ref={rootRef} className='inf-character-grid'>
            <ReferenceUploadCard
              label={t('Upload image')}
              disabled={uploadDisabled}
              onClick={() => fileRef.current?.click()}
            />
            {props.pendingUploads.map((item) => (
              <PendingUploadCard
                key={item.id}
                upload={item}
                onRetry={() => props.onRetryUpload?.(item.id)}
                onDismiss={() => props.onDismissUpload?.(item.id)}
              />
            ))}
            {props.uploadedCharacters.map((item) => {
              const selected = props.selectedUrls.includes(item.url)
              return (
                <PickerMediaCard
                  key={`up:${item.url}`}
                  kind='image'
                  displaySrc={
                    uploadThumbnails.get(item.url) ??
                    item.previewUrl ??
                    item.url
                  }
                  fallbackSrc={item.url}
                  title={item.fileName || t('Uploaded image')}
                  selected={selected}
                  disabled={isSubjectTarget && !selected && atSubjectLimit}
                  onSelect={() =>
                    handleChooseUrl(item.url, item.fileName, 'upload')
                  }
                  onPreview={
                    props.onPreviewImage
                      ? () => props.onPreviewImage?.(item.url)
                      : undefined
                  }
                />
              )
            })}
            {imageHistory.map((record) => {
              const submitUrl = taskAbsoluteImageUrl(record)
              const thumbUrl = taskCardImageUrl(record) ?? taskImageUrl(record)
              if (!submitUrl || !thumbUrl) return null
              const selected = props.selectedUrls.includes(submitUrl)
              return (
                <PickerMediaCard
                  key={`hist:${record.task_id}`}
                  kind='image'
                  displaySrc={thumbUrl}
                  fallbackSrc={taskImageUrl(record) ?? submitUrl}
                  title={t('History asset')}
                  selected={selected}
                  disabled={isSubjectTarget && !selected && atSubjectLimit}
                  onSelect={() =>
                    handleChooseUrl(submitUrl, undefined, 'history')
                  }
                  onPreview={
                    props.onPreviewImage
                      ? () => props.onPreviewImage?.(submitUrl)
                      : undefined
                  }
                />
              )
            })}
            {props.hasMore || props.loadMoreFailed ? (
              <div
                ref={sentinelRef}
                className='inf-picker-sentinel'
                aria-hidden
              />
            ) : null}
          </div>
          {props.hasMore || props.loadMoreFailed ? (
            <Button
              type='button'
              variant='ghost'
              className='inf-reference-picker-more'
              disabled={props.isFetchingMore}
              onClick={() => props.onLoadMore?.()}
            >
              {props.isFetchingMore ? (
                <Loader2 className='size-4 animate-spin' aria-hidden='true' />
              ) : null}
              {props.loadMoreFailed ? t('Retry loading more') : t('Load more')}
            </Button>
          ) : null}
        </>
      )}
    </ReferencePickerShell>
  )
}
