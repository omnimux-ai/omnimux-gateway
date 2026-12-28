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
import { useEffect, useRef, useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  ReferenceTemplateBrowser,
  useReferenceTemplateShuffleSeed,
  type ReferenceTemplateSlot,
} from '@/features/reference-templates'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { useAutoLoadMore } from '../hooks/use-auto-load-more'
import { useUploadThumbnails } from '../hooks/use-upload-thumbnails'
import {
  taskAbsoluteImageUrl,
  taskCardImageUrl,
  taskImageUrl,
} from '../lib/history'
import { referenceImageTasks } from '../lib/reference-candidates'
import { STYLING_REF_LABELS } from '../lib/styling'
import type { MotionCharacterSource, TaskRecord } from '../types'
import { PickerMediaCard } from './picker-media-card'
import { ReferenceUploadCard } from './reference-picker-controls'
import { ReferencePickerShell } from './reference-picker-shell'
import { SegmentedToggle } from './segmented-toggle'

const BUILDER_TEMPLATE_SLOTS: readonly ReferenceTemplateSlot[] = [
  'style',
  'lighting',
  'scene',
  'portrait',
]

const ALLOWED_BUILDER_IMAGE_TYPES = new Set([
  'image/png',
  'image/jpeg',
  'image/webp',
])

const SLOT_LABELS: Record<ReferenceTemplateSlot, string> = {
  ...STYLING_REF_LABELS,
  portrait: 'Character reference',
}

interface BuilderReferencePickerProps {
  open: boolean
  anchorRef?: RefObject<HTMLElement | null>
  selectedUrl?: string
  uploadedCharacters: MotionCharacterSource[]
  historyItems: TaskRecord[]
  busy?: boolean
  hasMore?: boolean
  isFetchingMore?: boolean
  loadMoreFailed?: boolean
  onLoadMore?: () => void
  onClose: () => void
  onUploadFile: (file: File) => void
  onSelectUrl: (url: string) => void
  onPreviewImage?: (url: string) => void
}

/** Floating reference picker for Character Design style references (local uploads + cloud templates). */
export function BuilderReferencePicker(props: BuilderReferencePickerProps) {
  const { t } = useTranslation()
  const [sourceTab, setSourceTab] = useState<'assets' | 'templates'>(
    'templates'
  )
  const [activeSlot, setActiveSlot] = useState<ReferenceTemplateSlot>('style')
  const [searchText, setSearchText] = useState('')
  const fileRef = useRef<HTMLInputElement>(null)
  const rootRef = useRef<HTMLDivElement>(null)
  const ownerId = useAuthStore((s) => s.auth.user?.id)
  const shuffleSeed = useReferenceTemplateShuffleSeed(props.open)

  useEffect(() => {
    if (!props.open) return
    setSearchText('')
  }, [props.open])

  const imageHistory = referenceImageTasks(props.historyItems).filter(
    (record) => Boolean(taskAbsoluteImageUrl(record))
  )
  const uploadThumbnails = useUploadThumbnails(
    ownerId,
    props.open && sourceTab === 'assets'
      ? props.uploadedCharacters.map((item) => item.url)
      : []
  )
  const sentinelRef = useAutoLoadMore({
    enabled: Boolean(
      props.open &&
      sourceTab === 'assets' &&
      props.hasMore &&
      !props.isFetchingMore
    ),
    rootRef,
    onLoadMore: () => props.onLoadMore?.(),
  })

  if (!props.open) return null

  const title = t('Style reference')

  return (
    <ReferencePickerShell
      open
      anchorRef={props.anchorRef}
      title={title}
      wide
      busy={props.busy}
      onClose={props.onClose}
      onDrop={(event) => {
        event.preventDefault()
        if (props.busy) return
        const file = [...(event.dataTransfer?.files ?? [])].find((item) =>
          ALLOWED_BUILDER_IMAGE_TYPES.has(item.type)
        )
        if (file) {
          props.onUploadFile(file)
          props.onClose()
        }
      }}
      headerContent={
        <div className='inf-picker-head-group'>
          <h3>{title}</h3>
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
        disabled={props.busy}
        className='sr-only'
        aria-label={t('Upload image')}
        onChange={(event) => {
          const file = event.currentTarget.files?.[0]
          event.currentTarget.value = ''
          if (file) {
            props.onUploadFile(file)
            props.onClose()
          }
        }}
      />

      {sourceTab === 'templates' ? (
        <div className='flex flex-col gap-2.5'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div
              className='flex flex-wrap items-center gap-1.5'
              role='tablist'
              aria-label={t('Category')}
            >
              {BUILDER_TEMPLATE_SLOTS.map((slot) => {
                const active = activeSlot === slot
                return (
                  <button
                    key={slot}
                    type='button'
                    role='tab'
                    aria-selected={active}
                    onClick={() => setActiveSlot(slot)}
                    className={cn(
                      'rounded-full border px-3 py-1 text-xs font-medium transition-colors',
                      active
                        ? 'border-primary bg-primary/15 text-foreground'
                        : 'border-border/70 text-muted-foreground hover:text-foreground'
                    )}
                  >
                    {t(SLOT_LABELS[slot])}
                  </button>
                )
              })}
            </div>
            <div className='relative w-full sm:w-48'>
              <Search
                className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2'
                aria-hidden='true'
              />
              <Input
                type='search'
                value={searchText}
                onChange={(event) => setSearchText(event.target.value)}
                placeholder={t('Search templates')}
                aria-label={t('Search templates')}
                className='h-8 pr-7 pl-8 text-xs'
              />
              {searchText ? (
                <button
                  type='button'
                  aria-label={t('Clear search')}
                  onClick={() => setSearchText('')}
                  className='text-muted-foreground hover:text-foreground absolute top-1/2 right-2 -translate-y-1/2'
                >
                  <X className='size-3.5' aria-hidden='true' />
                </button>
              ) : null}
            </div>
          </div>

          <ReferenceTemplateBrowser
            slot={activeSlot}
            shuffleSeed={shuffleSeed}
            selectedUrl={props.selectedUrl}
            searchQuery={searchText}
            hideSearchInput
            onSearchReset={() => setSearchText('')}
            compact
            onSelect={(selection) => {
              props.onSelectUrl(selection.url)
              props.onClose()
            }}
          />
        </div>
      ) : (
        <>
          <div ref={rootRef} className='inf-character-grid'>
            <ReferenceUploadCard
              label={t('Upload image')}
              disabled={props.busy}
              onClick={() => fileRef.current?.click()}
            />
            {props.uploadedCharacters.map((item) => {
              const selected = props.selectedUrl === item.url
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
                  disabled={props.busy}
                  onSelect={() => {
                    props.onSelectUrl(item.url)
                    props.onClose()
                  }}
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
              const selected = props.selectedUrl === submitUrl
              return (
                <PickerMediaCard
                  key={`hist:${record.task_id}`}
                  kind='image'
                  displaySrc={thumbUrl}
                  fallbackSrc={taskImageUrl(record) ?? submitUrl}
                  title={t('History asset')}
                  selected={selected}
                  disabled={props.busy}
                  onSelect={() => {
                    props.onSelectUrl(submitUrl)
                    props.onClose()
                  }}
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
