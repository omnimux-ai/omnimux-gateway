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
import { useEffect, useRef } from 'react'

import { usePrefersReducedMotion } from './hooks'

/**
 * Poster-first video. In `visible` mode the file is only fetched and played
 * while the tile is intersecting (optionally waiting for `window.load` when
 * `deferUntilLoad` is set). In `interaction` mode the tile stays on its
 * poster until hovered, focused, or clicked. `hold` keeps a tile paused on
 * its poster until the scripted demo reaches the generation step.
 */
export function LazyVideo(props: {
  src: string
  poster: string
  hold?: boolean
  className?: string
  activation?: 'visible' | 'interaction'
  deferUntilLoad?: boolean
  ariaLabel?: string
}) {
  const ref = useRef<HTMLVideoElement>(null)
  const reduced = usePrefersReducedMotion()
  const hold = props.hold ?? false
  const activation = props.activation ?? 'visible'
  const deferUntilLoad = props.deferUntilLoad ?? false

  useEffect(() => {
    const video = ref.current
    if (!video) return
    if (reduced || hold) {
      video.pause()
      return
    }

    const ensureSrcAndPlay = () => {
      if (!video.getAttribute('src')) video.src = props.src
      void video.play().catch(() => {})
    }

    if (activation === 'interaction') {
      let pinned = false
      const onActivate = () => {
        ensureSrcAndPlay()
      }
      const onPointerLeave = () => {
        if (!pinned && document.activeElement !== video) video.pause()
      }
      const onBlur = () => {
        if (!pinned) video.pause()
      }
      const togglePinned = () => {
        pinned = !pinned
        if (pinned) ensureSrcAndPlay()
        else video.pause()
      }
      const onKeyDown = (event: KeyboardEvent) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault()
          togglePinned()
        }
      }
      video.addEventListener('pointerenter', onActivate)
      video.addEventListener('focus', onActivate)
      video.addEventListener('pointerleave', onPointerLeave)
      video.addEventListener('blur', onBlur)
      video.addEventListener('click', togglePinned)
      video.addEventListener('keydown', onKeyDown)
      return () => {
        video.removeEventListener('pointerenter', onActivate)
        video.removeEventListener('focus', onActivate)
        video.removeEventListener('pointerleave', onPointerLeave)
        video.removeEventListener('blur', onBlur)
        video.removeEventListener('click', togglePinned)
        video.removeEventListener('keydown', onKeyDown)
      }
    }

    let observer: IntersectionObserver | null = null
    const startObserving = () => {
      observer = new IntersectionObserver(
        (entries) => {
          const entry = entries[0]
          if (entry?.isIntersecting) {
            ensureSrcAndPlay()
          } else {
            video.pause()
          }
        },
        { threshold: 0.25 }
      )
      observer.observe(video)
    }

    if (deferUntilLoad && document.readyState !== 'complete') {
      window.addEventListener('load', startObserving, { once: true })
      return () => {
        window.removeEventListener('load', startObserving)
        observer?.disconnect()
      }
    }

    startObserving()
    return () => observer?.disconnect()
  }, [props.src, hold, reduced, activation, deferUntilLoad])

  return (
    <video
      ref={ref}
      poster={props.poster}
      className={props.className}
      tabIndex={activation === 'interaction' ? 0 : undefined}
      aria-label={activation === 'interaction' ? props.ariaLabel : undefined}
      muted
      loop
      playsInline
      preload='none'
    />
  )
}
