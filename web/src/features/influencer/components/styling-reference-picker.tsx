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
    source?: 'upload' | 'history' | 'template'
  ) => void
  onSelectSlotTemplate: (
    slot: StylingRefSlot,
    selection: ReferenceTemplateSelection
  ) => void
  onSelectSlotUpload: (
    slot: StylingRefSlot,
    ref: StylingReferenceMeta
  ) => void
}

const SLOT_TITLES: Record<StylingRefSlot, string> = {
  costume: 'Outfit',
  pose: 'Pose',
  scene: 'Scene',
  style: 'Style reference',
  accessory: 'Accessories',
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

  const imageHistory = referenceImageTasks(props.historyItems).filter((record) =>
    Boolean(taskAbsoluteImageUrl(record))
  )

  const uploadThumbnails = useUploadThumbnails(
    ownerId,
    props.target && sourceTab === 'assets'
      ? props.uploadedCharacters.map((item) => item.url)
      : []
  )
  const sentinelRef = useAutoLoadMore({
    enabled: Boolean(props.target && sourceTab === 'assets' && props.hasMore),
    rootRef,
    onLoadMore: () => props.onLoadMore?.(),
  })

  const open = props.target !== null
  const templateSlot: ReferenceTemplateSlot =
    props.target?.kind === 'slot' ? props.target.slot : 'portrait'
  const title =
    props.target?.kind === 'slot'
      ? t(SLOT_TITLES[props.target.slot])
      : t('Character reference')

  const handleChooseUrl = (
    url: string,
    label?: string,
    source: 'upload' | 'history' = 'upload'
  ) => {
    if (!props.target) return
    if (props.target.kind === 'subject') {
      props.onSelectSubject(url, label, source)
      props.onClose()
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
      wide={sourceTab === 'templates'}
      busy={props.pendingUploads.some((item) => item.status === 'uploading')}
      onClose={props.onClose}
      headerContent={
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
      }
    >
      <input
        ref={fileRef}
        type='file'
        accept='image/png,image/jpeg,image/webp'
        multiple={props.target?.kind === 'subject'}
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
              props.onSelectSubject(selection.url, selection.title, 'template')
              props.onClose()
              return
            }
            props.onSelectSlotTemplate(props.target.slot, selection)
            props.onClose()
          }}
        />
      ) : (
        <div ref={rootRef} className='flex flex-col gap-3'>
          <div className='inf-picker-grid'>
            <ReferenceUploadCard
              label={t('Upload image')}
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
                  displaySrc={uploadThumbnails.get(item.url) ?? item.previewUrl ?? item.url}
                  fallbackSrc={item.url}
                  title={item.fileName || t('Uploaded image')}
                  selected={selected}
                  onSelect={() =>
                    handleChooseUrl(item.url, item.fileName, 'upload')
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
                  onSelect={() => handleChooseUrl(submitUrl, undefined, 'history')}
                />
              )
            })}
          </div>
          {props.hasMore || props.isFetchingMore || props.loadMoreFailed ? (
            <div
              ref={sentinelRef}
              className='flex items-center justify-center py-2'
            >
              {props.isFetchingMore ? (
                <Loader2
                  className='text-muted-foreground size-4 animate-spin'
                  aria-hidden='true'
                />
              ) : null}
              {!props.isFetchingMore && props.loadMoreFailed ? (
                <Button
                  size='sm'
                  variant='ghost'
                  onClick={() => props.onLoadMore?.()}
                >
                  {t('Retry')}
                </Button>
              ) : null}
            </div>
          ) : null}
        </div>
      )}
    </ReferencePickerShell>
  )
}
