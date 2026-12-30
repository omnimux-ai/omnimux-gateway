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
import { CheckCircle2, Lock, Maximize2, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'

import { writeWorkbenchMode } from '@/features/influencer/lib/workbench-mode'
import { trackToolCtaClick } from '@/lib/growth-tracking'

import { AGENT_PATHS } from '../../agent/content'
import { Icon } from '../../components/cn/icons'
import { useCopy, useLanding } from '../../i18n/context'
import type { ToolLocale } from '../content'
import type {
  ToolBreakdownResult,
  ToolResult,
  ToolTranscriptCue,
} from '../lib/api'
import { TOOL_BREAKDOWN_ENABLED } from '../lib/workbench-entry'
import { useViralRecreateEntry } from '../lib/workbench-handoff'
import { TranscriptWorkbench } from './transcript-workbench'

/** `TikTok · 2025-02-13`: the post date in UTC, independent of UI language. */
function postedLine(result: ToolResult, extra?: string): string {
  const parts = ['TikTok']
  if (result.created_at > 0) {
    parts.push(new Date(result.created_at * 1000).toISOString().slice(0, 10))
  }
  if (extra) parts.push(extra)
  return parts.join(' · ')
}

function ToolAuthor(props: { result: ToolResult; extra?: string }) {
  return (
    <div className='tool-who'>
      <i aria-hidden='true' />
      <div>
        <b>@{props.result.author.unique_id}</b>
        <span>{postedLine(props.result, props.extra)}</span>
      </div>
    </div>
  )
}

function formatDuration(ms: number): string {
  const total = Math.max(0, Math.round(ms / 1000))
  const minutes = String(Math.floor(total / 60)).padStart(2, '0')
  const seconds = String(total % 60).padStart(2, '0')
  return `${minutes}:${seconds}`
}

function formatFrame(width: number, height: number): string {
  if (!width || !height) return ''
  if (Math.abs(width / height - 9 / 16) < 0.02) return '9:16'
  return `${width}×${height}`
}

export function ToolVideoResult(props: { result: ToolResult }) {
  const copy = useCopy().toolPage
  const locale = useLanding().lang
  const startRecreate = useViralRecreateEntry(props.result)
  const video = props.result.video
  if (!video) return null
  const frame = formatFrame(video.width, video.height)
  return (
    <div className='tool-result' aria-live='polite'>
      <div className='tool-vid'>
        <video
          controls
          playsInline
          preload='metadata'
          poster={props.result.cover_url || undefined}
          src={video.preview_url}
        />
        <div>
          <ToolAuthor result={props.result} />
          {props.result.description ? (
            <p className='tool-desc'>{props.result.description}</p>
          ) : null}
          <div className='tool-chips'>
            {video.duration_ms > 0 ? (
              <span>{formatDuration(video.duration_ms)}</span>
            ) : null}
            {frame ? <span>{frame}</span> : null}
            <span>MP4</span>
          </div>
          <div className='tool-acts'>
            <a className='btn btn-light' href={video.download_url} download>
              <Icon name='dl' />
              {copy.downloadMp4}
            </a>
            <Link
              className='btn btn-primary'
              to='/influencer'
              onClick={(event) => {
                const outcome = startRecreate(event)
                if (!outcome.ok) {
                  toast.error(
                    copy.durationRange.replace('{duration}', outcome.duration)
                  )
                  return
                }
                trackToolCtaClick({
                  tool: 'video',
                  locale,
                  cta_id: 'workbench_recreate',
                  cta_variant: 'conservative',
                  placement: 'result_primary',
                })
              }}
            >
              <Icon name='spark' />
              {copy.recreateMine}
            </Link>
            {TOOL_BREAKDOWN_ENABLED ? (
              <Link className='btn btn-ghost' to='/influencer'>
                {copy.breakdown}
              </Link>
            ) : null}
          </div>
        </div>
      </div>
    </div>
  )
}

export function ToolPhotoResult(props: {
  result: ToolResult
  loggedIn: boolean
}) {
  const copy = useCopy().toolPage
  const navigate = useNavigate()
  const locale = useLanding().lang
  const images = props.result.images ?? []
  const count = copy.photoCount.replace('{count}', String(images.length))
  const zipUrl = props.result.zip_url
  return (
    <div className='tool-result' aria-live='polite'>
      <div className='tool-photo-head'>
        <ToolAuthor result={props.result} extra={count} />
        <span className='tool-spacer' />
        {props.loggedIn && zipUrl ? (
          <a className='btn btn-sm btn-ghost' href={zipUrl} download>
            {copy.downloadZip}
          </a>
        ) : null}
        {props.loggedIn ? null : (
          <>
            <span className='tool-lock' id='tool-zip-lock'>
              <Lock className='ico' aria-hidden='true' />
              {copy.zipLocked}
            </span>
            <button
              type='button'
              className='btn btn-sm btn-ghost'
              aria-describedby='tool-zip-lock'
              onClick={() =>
                void navigate({
                  to: '/sign-in',
                  search: {
                    redirect: `${window.location.pathname}${window.location.search}`,
                  },
                })
              }
            >
              {copy.downloadZip}
            </button>
          </>
        )}
      </div>
      <div className='tool-imgs'>
        {images.map((image, position) => {
          const n = String(position + 1)
          return (
            <div className='tool-img' key={image.index}>
              <img
                src={image.preview_url}
                alt={copy.imageAlt.replace('{n}', n)}
                loading='lazy'
                decoding='async'
              />
              <span className='tool-n'>{n.padStart(2, '0')}</span>
              <a
                href={image.download_url}
                download
                aria-label={copy.downloadImage.replace('{n}', n)}
              >
                <Icon name='dl' />
              </a>
            </div>
          )
        })}
      </div>
      <div className='tool-divider' />
      <div className='tool-btns'>
        <Link
          className='btn btn-primary'
          to='/influencer'
          onClick={() => {
            trackToolCtaClick({
              tool: 'photo',
              locale,
              cta_id: 'workbench_recreate',
              cta_variant: 'conservative',
              placement: 'result_primary',
            })
            writeWorkbenchMode('image')
          }}
        >
          {copy.recreatePhotos}
        </Link>
        {TOOL_BREAKDOWN_ENABLED ? (
          <Link className='btn btn-ghost' to='/influencer'>
            {copy.breakdown}
          </Link>
        ) : null}
      </div>
    </div>
  )
}

export function ToolTranscriptResult(props: {
  result: ToolResult
  locale: ToolLocale
  isDemo?: boolean
  demoTranslationTarget?: ToolLocale
  demoTranslation?: readonly ToolTranscriptCue[]
  demoBreakdown?: ToolBreakdownResult
  loggedIn?: boolean
  onRequireLogin?: () => void
  onResetDemo?: () => void
}) {
  return <TranscriptWorkbench key={props.result.id} {...props} />
}

function formatCompactCount(value: number): string {
  if (!Number.isFinite(value) || value < 0) return '0'
  if (value >= 1_000_000) {
    const trimmed = (value / 1_000_000)
      .toFixed(value >= 10_000_000 ? 1 : 2)
      .replace(/\.0+$/, '')
    return `${trimmed.includes('.') ? trimmed.replace(/0+$/, '') : trimmed}M`
  }
  if (value >= 1_000) {
    return `${(value / 1_000).toFixed(1).replace(/\.0$/, '')}K`
  }
  return String(Math.round(value))
}

function socialUserDocsUrl(locale: ToolLocale): string {
  const lang = locale === 'zh-CN' || locale === 'zh-TW' ? 'zh' : 'en'
  return `https://docs.omnimux.ai/${lang}/api-reference/social-data/tiktok/user-profile`
}

export function ToolAvatarResult(props: {
  result: ToolResult
  locale: ToolLocale
}) {
  const copy = useCopy().toolPage
  const profile = props.result.profile
  const [lightboxOpen, setLightboxOpen] = useState(false)
  const [naturalSize, setNaturalSize] = useState<{
    w: number
    h: number
  } | null>(null)

  useEffect(() => {
    setNaturalSize(null)
    setLightboxOpen(false)
  }, [profile?.preview_url])

  useEffect(() => {
    if (!lightboxOpen) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setLightboxOpen(false)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [lightboxOpen])

  if (!profile) return null
  const displayName = profile.nickname || `@${profile.unique_id}`
  const dimensions =
    naturalSize && naturalSize.w > 0 && naturalSize.h > 0
      ? `${naturalSize.w}×${naturalSize.h}`
      : null

  return (
    <>
      <div className='tool-result' aria-live='polite'>
        <div className='pfp-grid'>
          <button
            type='button'
            className='pfp-frame'
            aria-label={copy.fullSize}
            onClick={() => setLightboxOpen(true)}
          >
            <img
              src={profile.preview_url}
              alt={`${displayName} TikTok`}
              decoding='async'
              onLoad={(event) => {
                const target = event.currentTarget
                if (target.naturalWidth > 0 && target.naturalHeight > 0) {
                  setNaturalSize({
                    w: target.naturalWidth,
                    h: target.naturalHeight,
                  })
                }
              }}
            />
          </button>

          <div className='pfp-meta'>
            <div className='pfp-name-row'>
              <h2 className='pfp-name'>{displayName}</h2>
              {profile.verified ? (
                <CheckCircle2 className='pfp-verified' aria-hidden='true' />
              ) : null}
            </div>
            <div className='pfp-handle'>@{profile.unique_id}</div>
            {profile.bio ? <p className='pfp-bio'>{profile.bio}</p> : null}

            <div className='pfp-stats'>
              <div className='pfp-stat'>
                <strong>{formatCompactCount(profile.follower_count)}</strong>
                <span>{copy.statFollowers}</span>
              </div>
              <div className='pfp-stat'>
                <strong>{formatCompactCount(profile.following_count)}</strong>
                <span>{copy.statFollowing}</span>
              </div>
              <div className='pfp-stat'>
                <strong>{formatCompactCount(profile.video_count)}</strong>
                <span>{copy.statVideos}</span>
              </div>
            </div>

            <div className='pfp-specs'>
              {dimensions ? <span>{dimensions}</span> : null}
              <span>{profile.avatar_format}</span>
            </div>

            <div className='pfp-acts'>
              <a
                className='btn btn-primary'
                href={profile.download_url}
                download
              >
                <Icon name='dl' />
                {copy.downloadAvatar}
              </a>
              <button
                type='button'
                className='btn btn-ghost'
                onClick={() => setLightboxOpen(true)}
              >
                <Maximize2 className='ico' aria-hidden='true' />
                {copy.fullSize}
              </button>
            </div>
          </div>
        </div>

        <div className='tool-divider' />

        <div className='pfp-bridge'>
          <p>{copy.avatarBridgePrompt}</p>
          <div className='pfp-bridge-btns'>
            <a
              className='btn btn-sm btn-ghost'
              href={socialUserDocsUrl(props.locale)}
              target='_blank'
              rel='noopener noreferrer'
              onClick={() =>
                trackToolCtaClick({
                  tool: 'avatar',
                  locale: props.locale,
                  cta_id: 'social_data_api',
                  cta_variant: 'conservative',
                  placement: 'result_primary',
                })
              }
            >
              {copy.avatarBridgeApi}
            </a>
            <Link
              className='btn btn-sm btn-ghost'
              to={AGENT_PATHS[props.locale].cli}
              onClick={() =>
                trackToolCtaClick({
                  tool: 'avatar',
                  locale: props.locale,
                  cta_id: 'cli_install',
                  cta_variant: 'conservative',
                  placement: 'result_primary',
                })
              }
            >
              {copy.avatarBridgeCli}
            </Link>
          </div>
        </div>
      </div>

      {lightboxOpen ? (
        <div
          className='pfp-lightbox'
          role='dialog'
          aria-modal='true'
          aria-label={copy.fullSize}
          onClick={(event) => {
            if (event.target === event.currentTarget) setLightboxOpen(false)
          }}
        >
          <div className='pfp-lightbox-inner'>
            <div className='pfp-lightbox-img-wrap'>
              <img src={profile.preview_url} alt={`${displayName} TikTok`} />
            </div>
            <div className='pfp-lightbox-bar'>
              <a
                className='btn btn-primary'
                href={profile.download_url}
                download
              >
                <Icon name='dl' />
                {copy.downloadAvatar}
              </a>
              <button
                type='button'
                className='btn btn-ghost'
                onClick={() => setLightboxOpen(false)}
              >
                <X className='ico' aria-hidden='true' />
                {copy.close}
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </>
  )
}
