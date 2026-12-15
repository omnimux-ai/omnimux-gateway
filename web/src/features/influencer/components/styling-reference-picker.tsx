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

import { Loader2 } from 'lucide-react'
import { useEffect, useRef, useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  ReferenceTemplateBrowser,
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
  const fileRef = useRef<HTMLInputElement>(null)
  const rootRef = useRef<HTMLDivElement>(null)
  const ownerId = useAuthStore((s) => s.auth.user?.id)

  useEffect(() => {
    if (!props.target) return
    setSourceTab(props.target.kind === 'slot' ? 'templates' : 'assets')
  }, [props.target])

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

  const open = props.target !== null
  const templateSlot: ReferenceTemplateSlot =
    props.target?.kind === 'slot' ? props.target.slot : 'portrait'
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
            onChange={setSourceTab}
            ariaLabel={t('Source')}
            options={[
              { value: 'assets', label: t('My assets') },
              { value: 'templates', label: t('Reference templates') },
            ]}
            className='inf-pill'
          />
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
          selectedUrls={props.selectedUrls}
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
