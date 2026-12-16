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
import { ChevronDown, Images, Loader2, SlidersHorizontal } from 'lucide-react'
import { useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import {
  imageUpscaleAccept,
  videoUpscaleAccept,
  type UpscaleForm,
} from '../hooks/use-upscale'
import type { UpscaleMediaType } from '../types'
import { CharacterSlot } from './character-slot'
import { MediaSlot } from './media-slot'
import { PanelCard } from './panel-card'
import { SegmentedToggle } from './segmented-toggle'

const IMAGE_MODEL_META: Record<string, { labelKey: string }> = {
  'nano-banana-3': { labelKey: 'Detail enhance' },
  'volc-image-upscale': { labelKey: '2x sharpen' },
}

const VIDEO_MODEL_META: Record<string, { labelKey: string }> = {
  'volc-video-upscale-gen': { labelKey: 'Generative HD' },
  'volc-video-upscale-standard': { labelKey: 'Standard HD' },
  'volc-video-upscale-fast': { labelKey: 'Fast HD' },
}

const SCENE_LABEL_KEYS: Record<string, string> = {
  common: 'General',
  ugc: 'UGC',
  short_series: 'Short series',
  aigc: 'AIGC',
  old_film: 'Old film',
}

const ENHANCE_STYLE_KEYS: Record<string, string> = {
  hd: 'HD',
  natural: 'Natural',
}

const BITRATE_LEVEL_KEYS: Record<string, string> = {
  low: 'Low',
  medium: 'Medium',
  high: 'High',
}

interface ChipOption {
  value: string
  label: string
  selected: boolean
  disabled?: boolean
  dataModel?: string
  unavailableTitle?: string
  unavailableDescId?: string
}

interface ChipGroupProps {
  label: string
  layoutClass: string
  busy: boolean
  options: ChipOption[]
  onSelect: (value: string) => void
}

function ChipGroup(props: ChipGroupProps) {
  return (
    <div className='inf-upscale-field'>
      <span className='inf-upscale-field-label'>{props.label}</span>
      <div
        role='radiogroup'
        aria-label={props.label}
        className={props.layoutClass}
      >
        {props.options.map((opt) => (
          <button
            key={opt.value || 'auto'}
            type='button'
            role='radio'
            aria-checked={opt.selected}
            data-model={opt.dataModel}
            disabled={props.busy || opt.disabled}
            title={opt.unavailableTitle ?? opt.label}
            aria-describedby={opt.unavailableDescId}
            onClick={() => props.onSelect(opt.value)}
            className={cn(
              'inf-upscale-chip',
              opt.selected && 'inf-upscale-chip-active'
            )}
          >
            {opt.label}
          </button>
        ))}
      </div>
      {props.options.map((opt) =>
        opt.unavailableDescId && opt.unavailableTitle ? (
          <span key={`desc-${opt.value}`} id={opt.unavailableDescId} hidden>
            {opt.unavailableTitle}
          </span>
        ) : null
      )}
    </div>
  )
}

interface UpscaleNumberRowProps {
  id: string
  label: string
  unit: string
  min: number
  max: number
  placeholder: string
  value: string
  busy: boolean
  onChange: (value: string) => void
}

function UpscaleNumberRow(props: UpscaleNumberRowProps) {
  const unitId = `${props.id}-unit`
  return (
    <div className='inf-upscale-kv-row'>
      <Label htmlFor={props.id} className='inf-upscale-field-label'>
        {props.label}
      </Label>
      <InputGroup className='inf-upscale-input-group'>
        <InputGroupInput
          id={props.id}
          type='number'
          inputMode='numeric'
          min={props.min}
          max={props.max}
          placeholder={props.placeholder}
          value={props.value}
          disabled={props.busy}
          aria-describedby={unitId}
          onChange={(event) => props.onChange(event.target.value)}
          className='inf-upscale-input-control'
        />
        <InputGroupAddon
          id={unitId}
          align='inline-end'
          className='inf-upscale-input-unit'
        >
          {props.unit}
        </InputGroupAddon>
      </InputGroup>
    </div>
  )
}

interface Props {
  assetsRef?: RefObject<HTMLElement | null>
  isGuest?: boolean
  upscale: UpscaleForm
  submitting?: boolean
  onBeforePick?: () => boolean
  onPreviewImage?: (url: string) => void
  onPreviewVideo?: (url: string) => void
}

/** Image and video upscaling workspace panel inside the studio sidebar. */
export function UpscalePanel(props: Props) {
  const { t } = useTranslation()
  const { upscale } = props
  const [advancedOpen, setAdvancedOpen] = useState(false)

  const busy = Boolean(props.submitting)
  const imageModel = upscale.activeImageModel
  const videoModel = upscale.activeVideoModel
  const imageModels = upscale.imageModels
  const videoModels = upscale.videoModels
  const isImage = upscale.mediaType === 'image'

  const mediaOptions: { value: UpscaleMediaType; label: string }[] = [
    { value: 'image', label: t('Image upscale') },
    { value: 'video', label: t('Video upscale') },
  ]

  const imageFormats = (imageModel.output_formats ?? []).filter(
    (fmt) => fmt !== 'jpg'
  )
  const videoAccept = videoUpscaleAccept(
    upscale.options.upscale.video.containers
  )
  const videoSource = upscale.videoSource
  const videoPreviewUrl =
    videoSource?.kind === 'history' ? videoSource.previewUrl : videoSource?.url
  const videoCaption =
    videoSource?.kind === 'history' ? videoSource.label : videoSource?.fileName
  const videoBadge =
    videoSource?.kind === 'upload' && videoSource.durationSec
      ? `${videoSource.durationSec}s`
      : undefined

  const activeModels = isImage ? imageModels : videoModels
  const activeMetaMap = isImage ? IMAGE_MODEL_META : VIDEO_MODEL_META
  const activeModelId = isImage ? imageModel.id : videoModel.id
  const activeModelAvailable =
    props.isGuest || (isImage ? imageModel.available : videoModel.available)
  const onSelectModel = isImage
    ? upscale.setImageModelId
    : upscale.setVideoModelId

  const hasAdvancedOverride = Boolean(
    upscale.resolutionLimit.trim() ||
    upscale.fps.trim() ||
    upscale.bitrateLevel ||
    upscale.bitrate.trim()
  )

  const limitMin = videoModel.resolution_limit_min ?? 128
  const limitMax = videoModel.resolution_limit_max ?? 2160

  let paramFields: React.ReactNode = null
  if (activeModelAvailable && isImage) {
    paramFields = (
      <>
        {imageModel.resolutions?.length ? (
          <ChipGroup
            label={t('Resolution')}
            layoutClass={
              imageModel.resolutions.length <= 2
                ? 'inf-upscale-chip-grid grid-cols-2'
                : 'inf-upscale-chip-grid grid-cols-3'
            }
            busy={busy}
            options={imageModel.resolutions.map((res) => ({
              value: res,
              label: res.toUpperCase(),
              selected: upscale.imageResolution === res,
            }))}
            onSelect={upscale.setImageResolution}
          />
        ) : null}

        {imageFormats.length ? (
          <ChipGroup
            label={t('Format')}
            layoutClass={
              imageFormats.length <= 2
                ? 'inf-upscale-chip-grid grid-cols-2'
                : 'inf-upscale-chip-grid grid-cols-3'
            }
            busy={busy}
            options={imageFormats.map((fmt) => ({
              value: fmt,
              label: fmt.toUpperCase(),
              selected: upscale.outputFormat === fmt,
            }))}
            onSelect={upscale.setOutputFormat}
          />
        ) : null}
      </>
    )
  } else if (activeModelAvailable) {
    paramFields = (
      <>
        <ChipGroup
          label={t('Resolution')}
          layoutClass='inf-upscale-chip-grid grid-cols-4'
          busy={busy}
          options={videoModel.resolutions.map((res) => ({
            value: res,
            label: res.toUpperCase(),
            selected:
              upscale.resolutionLimit.trim() === '' &&
              upscale.videoResolution === res,
          }))}
          onSelect={upscale.setVideoResolution}
        />

        {videoModel.scenes?.length ? (
          <ChipGroup
            label={t('Scene')}
            layoutClass='inf-upscale-chip-flow inf-upscale-chip-flow-3'
            busy={busy}
            options={[
              { value: '', label: t('Auto'), selected: upscale.scene === '' },
              ...videoModel.scenes.map((item) => ({
                value: item,
                label: t(SCENE_LABEL_KEYS[item] ?? item),
                selected: upscale.scene === item,
              })),
            ]}
            onSelect={upscale.setScene}
          />
        ) : null}

        {videoModel.enhance_styles?.length ? (
          <ChipGroup
            label={t('Enhance style')}
            layoutClass='inf-upscale-chip-flow inf-upscale-chip-flow-3'
            busy={busy}
            options={[
              {
                value: '',
                label: t('Auto'),
                selected: upscale.enhanceStyle === '',
              },
              ...videoModel.enhance_styles.map((style) => ({
                value: style,
                label: t(ENHANCE_STYLE_KEYS[style] ?? style),
                selected: upscale.enhanceStyle === style,
              })),
            ]}
            onSelect={upscale.setEnhanceStyle}
          />
        ) : null}

        <Collapsible
          open={advancedOpen}
          onOpenChange={setAdvancedOpen}
          className='inf-upscale-adv'
        >
          <CollapsibleTrigger
            render={
              <button type='button' className='inf-upscale-adv-trigger'>
                <span>{t('Advanced settings')}</span>
                <span className='inf-upscale-adv-right'>
                  {hasAdvancedOverride ? (
                    <span className='inf-acc-active-dot' aria-hidden='true' />
                  ) : null}
                  <ChevronDown
                    className={cn(
                      'size-3.5 transition-transform duration-150 motion-reduce:transition-none',
                      advancedOpen && 'rotate-180'
                    )}
                    aria-hidden='true'
                  />
                </span>
              </button>
            }
          />
          <CollapsibleContent className='inf-upscale-adv-body'>
            <ChipGroup
              label={t('Bitrate preset')}
              layoutClass='inf-upscale-chip-flow inf-upscale-chip-flow-4'
              busy={busy}
              options={[
                {
                  value: '',
                  label: t('Auto'),
                  selected: upscale.bitrateLevel === '',
                },
                ...videoModel.bitrate_levels.map((level) => ({
                  value: level,
                  label: t(BITRATE_LEVEL_KEYS[level] ?? level),
                  selected: upscale.bitrateLevel === level,
                })),
              ]}
              onSelect={upscale.setBitrateLevel}
            />

            {videoModel.supports_resolution_limit ? (
              <UpscaleNumberRow
                id='upscale-resolution-limit'
                label={t('Short-edge limit')}
                unit='px'
                min={limitMin}
                max={limitMax}
                placeholder={`${limitMin}-${limitMax}`}
                value={upscale.resolutionLimit}
                busy={busy}
                onChange={upscale.setResolutionLimit}
              />
            ) : null}

            <UpscaleNumberRow
              id='upscale-fps'
              label={t('FPS')}
              unit='fps'
              min={videoModel.fps_min}
              max={videoModel.fps_max}
              placeholder={`${videoModel.fps_min}-${videoModel.fps_max}`}
              value={upscale.fps}
              busy={busy}
              onChange={upscale.setFps}
            />

            <UpscaleNumberRow
              id='upscale-bitrate'
              label={t('Target bitrate')}
              unit='kbps'
              min={videoModel.bitrate_min_kbps}
              max={videoModel.bitrate_max_kbps}
              placeholder={`${videoModel.bitrate_min_kbps}-${videoModel.bitrate_max_kbps}`}
              value={upscale.bitrate}
              busy={busy}
              onChange={upscale.setBitrate}
            />
          </CollapsibleContent>
        </Collapsible>
      </>
    )
  }

  let settingsContent: React.ReactNode
  if (upscale.optionsPending) {
    settingsContent = (
      <div
        aria-busy='true'
        aria-label={t('Loading upscale options')}
        className='flex flex-col gap-2'
      >
        <Skeleton className='h-9 w-full rounded-full' />
        <Skeleton className='h-9 w-full rounded-full' />
      </div>
    )
  } else if (upscale.optionsError) {
    settingsContent = (
      <div className='flex flex-col items-start gap-2 px-1 py-1.5 text-xs text-[var(--inf-txt-2)]'>
        <span>{t('Failed to load upscale options')}</span>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={upscale.optionsRetrying}
          onClick={upscale.retryOptions}
        >
          {upscale.optionsRetrying ? (
            <Loader2
              className='mr-1.5 size-3.5 animate-spin'
              aria-hidden='true'
            />
          ) : null}
          {t('Retry')}
        </Button>
      </div>
    )
  } else {
    settingsContent = (
      <div className='inf-upscale-settings'>
        <ChipGroup
          label={t('Mode')}
          layoutClass={
            activeModels.length <= 2
              ? 'inf-upscale-chip-flow inf-upscale-chip-flow-2'
              : 'inf-upscale-chip-flow inf-upscale-chip-flow-3'
          }
          busy={busy}
          options={activeModels.map((model) => {
            const meta = activeMetaMap[model.id]
            const unavailable = !props.isGuest && !model.available
            const selected = !unavailable && activeModelId === model.id
            return {
              value: model.id,
              label: meta ? t(meta.labelKey) : model.id,
              selected,
              disabled: unavailable,
              dataModel: model.id,
              unavailableTitle: unavailable
                ? t('Currently unavailable')
                : undefined,
              unavailableDescId: unavailable
                ? `upscale-unavail-${model.id}`
                : undefined,
            }
          })}
          onSelect={onSelectModel}
        />
        {paramFields}
      </div>
    )
  }

  return (
    <div className='inf-panel-pad inf-sidebar-content flex shrink-0 flex-col gap-2'>
      <SegmentedToggle
        value={upscale.mediaType}
        onChange={upscale.setMediaType}
        options={mediaOptions}
        ariaLabel={t('HD upscale')}
        className='inf-pill'
        block
      />

      <PanelCard
        panelRef={props.assetsRef}
        icon={Images}
        label={t('Source media')}
      >
        {isImage ? (
          <CharacterSlot
            label={t('Add source image')}
            hint={
              imageModel.max_images <= 1
                ? 'PNG / JPEG / BMP'
                : t('Up to {{count}} images', { count: imageModel.max_images })
            }
            accept={imageUpscaleAccept(imageModel.id)}
            multiple={imageModel.max_images > 1}
            max={imageModel.max_images}
            characters={upscale.imageSlotCharacters}
            busy={busy || upscale.imageUploading}
            onOpenPicker={() => {
              if (props.onBeforePick?.() === false) return
              upscale.openImagePicker()
            }}
            onRemoveCharacter={upscale.removeImageAt}
            onPreviewImage={props.onPreviewImage}
            onPickDirectFiles={(files) => {
              if (props.onBeforePick?.() === false) return
              void upscale.pickImageFiles(files)
            }}
          />
        ) : (
          <MediaSlot
            kind='video'
            label={t('Add source video')}
            hint='MP4 / MOV / MKV'
            accept={videoAccept}
            previewUrl={videoPreviewUrl}
            badge={videoBadge}
            caption={videoCaption}
            busy={busy || upscale.videoUploading}
            onPreviewVideo={props.onPreviewVideo}
            onBeforePick={props.onBeforePick}
            onOpenPicker={() => {
              if (props.onBeforePick?.() === false) return
              upscale.openVideoPicker()
            }}
            pickerBusy={busy}
            onPick={(file) => {
              if (props.onBeforePick?.() === false) return
              void upscale.pickVideoFile(file)
            }}
            onClear={upscale.clearVideo}
          />
        )}
      </PanelCard>

      <PanelCard icon={SlidersHorizontal} label={t('Quality settings')}>
        {settingsContent}
      </PanelCard>
    </div>
  )
}
