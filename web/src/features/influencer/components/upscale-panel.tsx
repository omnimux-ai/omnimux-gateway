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
import {
  ChevronDown,
  Images,
  Loader2,
  Settings2,
  SlidersHorizontal,
} from 'lucide-react'
import { useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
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

const IMAGE_MODEL_META: Record<string, { labelKey: string; badge?: string }> = {
  'nano-banana-3': { labelKey: 'Detail enhance' },
  'volc-image-upscale': { labelKey: '2x sharpen' },
}

const VIDEO_MODEL_META: Record<string, { labelKey: string; badge?: string }> = {
  'volc-video-upscale-gen': { labelKey: 'Generative HD', badge: 'SDR' },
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

  const imageFormats = imageModel.output_formats ?? []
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

  let modeContent: React.ReactNode
  if (upscale.optionsPending) {
    modeContent = (
      <div
        aria-busy='true'
        aria-label={t('Loading upscale options')}
        className='flex flex-col gap-1.5'
      >
        <Skeleton className='h-9 w-full rounded-lg' />
        <Skeleton className='h-9 w-full rounded-lg' />
      </div>
    )
  } else if (upscale.optionsError) {
    modeContent = (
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
    modeContent = (
      <div
        role='radiogroup'
        aria-label={t('Mode')}
        className='flex flex-col gap-1.5'
      >
        {activeModels.map((model) => {
          const meta = activeMetaMap[model.id]
          const unavailable = !props.isGuest && !model.available
          const selected = !unavailable && activeModelId === model.id
          return (
            <Button
              key={model.id}
              type='button'
              role='radio'
              aria-checked={selected}
              data-model={model.id}
              variant='ghost'
              disabled={busy || unavailable}
              title={unavailable ? t('Currently unavailable') : undefined}
              onClick={() => onSelectModel(model.id)}
              className={cn(
                'h-9 w-full justify-between rounded-lg border px-2.5 text-xs font-medium',
                selected
                  ? 'border-[var(--inf-line-2)] bg-[var(--inf-surface)] text-[var(--inf-txt)]'
                  : 'border-transparent bg-[var(--inf-surface-soft)] text-[var(--inf-txt-2)] hover:text-[var(--inf-txt)]'
              )}
            >
              <span className='truncate'>
                {meta ? t(meta.labelKey) : model.id}
              </span>
              <span className='flex shrink-0 items-center gap-1'>
                {meta?.badge ? (
                  <Badge variant='secondary'>{meta.badge}</Badge>
                ) : null}
                {unavailable ? (
                  <span className='text-[11px] font-normal text-[var(--inf-txt-3)]'>
                    {t('Currently unavailable')}
                  </span>
                ) : null}
              </span>
            </Button>
          )
        })}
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

      <PanelCard icon={SlidersHorizontal} label={t('Mode')}>
        {modeContent}
      </PanelCard>

      {!upscale.optionsPending &&
      !upscale.optionsError &&
      activeModelAvailable ? (
        <PanelCard icon={Settings2} label={t('Parameters')}>
          {isImage ? (
            <div className='flex flex-col gap-2.5'>
              {imageModel.resolutions?.length ? (
                <div className='flex items-center gap-2'>
                  <span className='inf-param-label'>{t('Resolution')}</span>
                  <SegmentedToggle
                    value={upscale.imageResolution}
                    onChange={(value) => {
                      if (!busy) upscale.setImageResolution(value)
                    }}
                    options={imageModel.resolutions.map((res) => ({
                      value: res,
                      label: res.toUpperCase(),
                    }))}
                    ariaLabel={t('Resolution')}
                  />
                </div>
              ) : null}
              {imageFormats.length ? (
                <div className='flex items-center gap-2'>
                  <span className='inf-param-label'>{t('Format')}</span>
                  <SegmentedToggle
                    value={upscale.outputFormat}
                    onChange={(value) => {
                      if (!busy) upscale.setOutputFormat(value)
                    }}
                    options={imageFormats
                      .filter((fmt) => fmt !== 'jpg')
                      .map((fmt) => ({
                        value: fmt,
                        label: fmt.toUpperCase(),
                      }))}
                    ariaLabel={t('Format')}
                  />
                </div>
              ) : null}
              {imageModel.scale_factor && !imageModel.resolutions?.length ? (
                <div className='flex items-center justify-between text-xs'>
                  <span className='text-[var(--inf-txt-2)]'>
                    {t('Output scale')}
                  </span>
                  <Badge variant='secondary'>{`${imageModel.scale_factor}x`}</Badge>
                </div>
              ) : null}
            </div>
          ) : (
            <div className='flex flex-col gap-3'>
              <div className='flex flex-col gap-1.5'>
                <span className='text-xs font-medium text-[var(--inf-txt-2)]'>
                  {t('Resolution')}
                </span>
                <div
                  role='radiogroup'
                  aria-label={t('Resolution')}
                  className='grid grid-cols-4 gap-1'
                >
                  {videoModel.resolutions.map((res) => {
                    const selected =
                      upscale.resolutionLimit.trim() === '' &&
                      upscale.videoResolution === res
                    return (
                      <Button
                        key={res}
                        type='button'
                        role='radio'
                        aria-checked={selected}
                        variant='ghost'
                        size='sm'
                        disabled={busy}
                        onClick={() => upscale.setVideoResolution(res)}
                        className={cn(
                          'h-7 rounded-md border px-1.5 text-xs font-medium',
                          selected
                            ? 'border-[var(--inf-line-2)] bg-[var(--inf-surface)] text-[var(--inf-txt)]'
                            : 'border-transparent bg-[var(--inf-surface-soft)] text-[var(--inf-txt-2)] hover:text-[var(--inf-txt)]'
                        )}
                      >
                        {res.toUpperCase()}
                      </Button>
                    )
                  })}
                </div>
              </div>

              {videoModel.scenes?.length ? (
                <div className='flex flex-col gap-1.5'>
                  <span className='text-xs font-medium text-[var(--inf-txt-2)]'>
                    {t('Scene')}
                  </span>
                  <div
                    role='radiogroup'
                    aria-label={t('Scene')}
                    className='grid grid-cols-3 gap-1'
                  >
                    {[
                      { value: '', label: t('Auto') },
                      ...videoModel.scenes.map((item) => ({
                        value: item,
                        label: t(SCENE_LABEL_KEYS[item] ?? item),
                      })),
                    ].map((opt) => {
                      const selected = upscale.scene === opt.value
                      return (
                        <Button
                          key={opt.value || 'auto'}
                          type='button'
                          role='radio'
                          aria-checked={selected}
                          variant='ghost'
                          size='sm'
                          disabled={busy}
                          onClick={() => upscale.setScene(opt.value)}
                          className={cn(
                            'h-7 truncate rounded-md border px-1.5 text-xs font-medium',
                            selected
                              ? 'border-[var(--inf-line-2)] bg-[var(--inf-surface)] text-[var(--inf-txt)]'
                              : 'border-transparent bg-[var(--inf-surface-soft)] text-[var(--inf-txt-2)] hover:text-[var(--inf-txt)]'
                          )}
                        >
                          {opt.label}
                        </Button>
                      )
                    })}
                  </div>
                </div>
              ) : null}

              {videoModel.enhance_styles?.length ? (
                <div className='flex items-center gap-2'>
                  <span className='inf-param-label'>{t('Enhance style')}</span>
                  <SegmentedToggle
                    value={upscale.enhanceStyle}
                    onChange={(value) => {
                      if (!busy) upscale.setEnhanceStyle(value)
                    }}
                    options={[
                      { value: '', label: t('Auto') },
                      ...videoModel.enhance_styles.map((style) => ({
                        value: style,
                        label: t(ENHANCE_STYLE_KEYS[style] ?? style),
                      })),
                    ]}
                    ariaLabel={t('Enhance style')}
                  />
                </div>
              ) : null}

              <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
                <CollapsibleTrigger
                  render={
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      className='h-8 w-full justify-between px-1 text-xs font-medium text-[var(--inf-txt-2)]'
                    >
                      <span>{t('Advanced settings')}</span>
                      <ChevronDown
                        className={cn(
                          'size-3.5 transition-transform',
                          advancedOpen && 'rotate-180'
                        )}
                        aria-hidden='true'
                      />
                    </Button>
                  }
                />
                <CollapsibleContent className='flex flex-col gap-2.5 pt-2'>
                  {videoModel.supports_resolution_limit ? (
                    <div className='flex flex-col gap-1'>
                      <Label
                        htmlFor='upscale-resolution-limit'
                        className='text-xs text-[var(--inf-txt-2)]'
                      >
                        {t('Short-edge limit')}
                      </Label>
                      <Input
                        id='upscale-resolution-limit'
                        type='number'
                        min={videoModel.resolution_limit_min ?? 128}
                        max={videoModel.resolution_limit_max ?? 2160}
                        placeholder='128-2160'
                        value={upscale.resolutionLimit}
                        disabled={busy}
                        onChange={(event) =>
                          upscale.setResolutionLimit(event.target.value)
                        }
                        className='h-8 text-xs'
                      />
                    </div>
                  ) : null}

                  <div className='flex flex-col gap-1'>
                    <Label
                      htmlFor='upscale-fps'
                      className='text-xs text-[var(--inf-txt-2)]'
                    >
                      {t('FPS')}
                    </Label>
                    <Input
                      id='upscale-fps'
                      type='number'
                      min={videoModel.fps_min}
                      max={videoModel.fps_max}
                      placeholder={`${videoModel.fps_min}-${videoModel.fps_max}`}
                      value={upscale.fps}
                      disabled={busy}
                      onChange={(event) => upscale.setFps(event.target.value)}
                      className='h-8 text-xs'
                    />
                  </div>

                  <div className='flex flex-col gap-1'>
                    <span className='text-xs text-[var(--inf-txt-2)]'>
                      {t('Bitrate preset')}
                    </span>
                    <SegmentedToggle
                      value={upscale.bitrateLevel}
                      onChange={(value) => {
                        if (!busy) upscale.setBitrateLevel(value)
                      }}
                      options={[
                        { value: '', label: t('Auto') },
                        ...videoModel.bitrate_levels.map((level) => ({
                          value: level,
                          label: t(BITRATE_LEVEL_KEYS[level] ?? level),
                        })),
                      ]}
                      ariaLabel={t('Bitrate preset')}
                      block
                    />
                  </div>

                  <div className='flex flex-col gap-1'>
                    <Label
                      htmlFor='upscale-bitrate'
                      className='text-xs text-[var(--inf-txt-2)]'
                    >
                      {t('Target bitrate (kbps)')}
                    </Label>
                    <Input
                      id='upscale-bitrate'
                      type='number'
                      min={videoModel.bitrate_min_kbps}
                      max={videoModel.bitrate_max_kbps}
                      placeholder={`${videoModel.bitrate_min_kbps}-${videoModel.bitrate_max_kbps}`}
                      value={upscale.bitrate}
                      disabled={busy}
                      onChange={(event) =>
                        upscale.setBitrate(event.target.value)
                      }
                      className='h-8 text-xs'
                    />
                  </div>
                </CollapsibleContent>
              </Collapsible>
            </div>
          )}
        </PanelCard>
      ) : null}
    </div>
  )
}
