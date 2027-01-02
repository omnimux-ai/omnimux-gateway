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
import type { IconName } from './data'

/** One inline sprite keeps the page at a single icon request. */
export function IconSprite() {
  return (
    <svg
      width='0'
      height='0'
      style={{ position: 'absolute' }}
      aria-hidden='true'
    >
      <defs>
        <symbol id='i-flame' viewBox='0 0 24 24'>
          <path d='M8.5 14.5A2.5 2.5 0 0 0 11 12c0-1.38-.5-2-1-3-1.07-2.14-.22-4.05 2-6 .5 2.5 2 4.9 4 6.5 2 1.6 3 3.5 3 5.5a7 7 0 1 1-14 0c0-1.15.43-2.29 1-3a2.5 2.5 0 0 0 2.5 2.5z' />
        </symbol>
        <symbol id='i-scan' viewBox='0 0 24 24'>
          <path d='M3 7V5a2 2 0 0 1 2-2h2M17 3h2a2 2 0 0 1 2 2v2M21 17v2a2 2 0 0 1-2 2h-2M7 21H5a2 2 0 0 1-2-2v-2' />
          <circle cx='12' cy='12' r='3' />
          <path d='m16 16-1.9-1.9' />
        </symbol>
        <symbol id='i-clap' viewBox='0 0 24 24'>
          <path d='M20.2 6 3 11l-.9-2.4c-.3-1.1.3-2.2 1.3-2.5l13.5-4c1.1-.3 2.2.3 2.5 1.3Z' />
          <path d='m6.2 5.3 3.1 3.9M12.4 3.4l3.1 4' />
          <path d='M3 11h18v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z' />
        </symbol>
        <symbol id='i-send' viewBox='0 0 24 24'>
          <path d='m22 2-7 20-4-9-9-4Z' />
          <path d='M22 2 11 13' />
        </symbol>
        <symbol id='i-chart' viewBox='0 0 24 24'>
          <path d='M3 3v18h18' />
          <path d='m19 9-5 5-4-4-3 3' />
        </symbol>
        <symbol id='i-spark' viewBox='0 0 24 24'>
          <path d='M12 3l1.8 4.7 4.7 1.8-4.7 1.8L12 16l-1.8-4.7L5.5 9.5l4.7-1.8z' />
          <path d='M19 15l.7 1.8 1.8.7-1.8.7L19 20l-.7-1.8-1.8-.7 1.8-.7z' />
        </symbol>
        <symbol id='i-link' viewBox='0 0 24 24'>
          <path d='M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71' />
          <path d='M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71' />
        </symbol>
        <symbol id='i-at' viewBox='0 0 24 24'>
          <circle cx='12' cy='12' r='4' />
          <path d='M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8' />
        </symbol>
        <symbol id='i-plus' viewBox='0 0 24 24'>
          <path d='M12 5v14M5 12h14' />
        </symbol>
        <symbol id='i-book' viewBox='0 0 24 24'>
          <path d='M12 7v14' />
          <path d='M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z' />
        </symbol>
        <symbol id='i-up' viewBox='0 0 24 24'>
          <path d='M12 19V5M5 12l7-7 7 7' />
        </symbol>
        <symbol id='i-right' viewBox='0 0 24 24'>
          <path d='M5 12h14M13 6l6 6-6 6' />
        </symbol>
        <symbol id='i-check' viewBox='0 0 24 24'>
          <path d='M20 6 9 17l-5-5' />
        </symbol>
        <symbol id='i-cal' viewBox='0 0 24 24'>
          <rect x='3' y='4' width='18' height='18' rx='2' />
          <path d='M16 2v4M8 2v4M3 10h18' />
        </symbol>
        <symbol id='i-img' viewBox='0 0 24 24'>
          <rect x='3' y='3' width='18' height='18' rx='2' />
          <circle cx='9' cy='9' r='2' />
          <path d='m21 15-3.1-3.1a2 2 0 0 0-2.8 0L6 21' />
        </symbol>
        <symbol id='i-video' viewBox='0 0 24 24'>
          <path d='m22 8-6 4 6 4V8Z' />
          <rect x='2' y='6' width='14' height='12' rx='2' />
        </symbol>
        <symbol id='i-mic' viewBox='0 0 24 24'>
          <path d='M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z' />
          <path d='M19 10v2a7 7 0 0 1-14 0v-2M12 19v3' />
        </symbol>
        <symbol id='i-cut' viewBox='0 0 24 24'>
          <circle cx='6' cy='6' r='3' />
          <circle cx='6' cy='18' r='3' />
          <path d='M20 4 8.12 15.88M14.47 14.48 20 20M8.12 8.12 12 12' />
        </symbol>
        <symbol id='i-layers' viewBox='0 0 24 24'>
          <path d='m12 2 10 5-10 5L2 7Z' />
          <path d='m2 17 10 5 10-5M2 12l10 5 10-5' />
        </symbol>
        <symbol id='i-grid' viewBox='0 0 24 24'>
          <rect x='3' y='3' width='7' height='7' rx='1.5' />
          <rect x='14' y='3' width='7' height='7' rx='1.5' />
          <rect x='14' y='14' width='7' height='7' rx='1.5' />
          <rect x='3' y='14' width='7' height='7' rx='1.5' />
        </symbol>
        <symbol id='i-folder' viewBox='0 0 24 24'>
          <path d='M4 20h16a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z' />
        </symbol>
        <symbol id='i-bulb' viewBox='0 0 24 24'>
          <path d='M15 14c.2-1 .7-1.7 1.5-2.5 1-.9 1.5-2.2 1.5-3.5A6 6 0 0 0 6 8c0 1 .2 2.2 1.5 3.5.7.7 1.3 1.5 1.5 2.5M9 18h6M10 22h4' />
        </symbol>
        <symbol id='i-box' viewBox='0 0 24 24'>
          <path d='M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z' />
          <path d='m3.3 7 8.7 5 8.7-5M12 22V12' />
        </symbol>
        <symbol id='i-chat' viewBox='0 0 24 24'>
          <path d='M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z' />
        </symbol>
        <symbol id='i-flow' viewBox='0 0 24 24'>
          <rect x='3' y='3' width='8' height='8' rx='2' />
          <path d='M7 11v4a2 2 0 0 0 2 2h4' />
          <rect x='13' y='13' width='8' height='8' rx='2' />
        </symbol>
        <symbol id='i-apps' viewBox='0 0 24 24'>
          <rect x='3' y='3' width='7' height='7' rx='2' />
          <rect x='14' y='3' width='7' height='7' rx='3.5' />
          <rect x='3' y='14' width='7' height='7' rx='2' />
          <rect x='14' y='14' width='7' height='7' rx='2' />
        </symbol>
        <symbol id='i-term' viewBox='0 0 24 24'>
          <path d='m4 17 6-6-6-6M12 19h8' />
        </symbol>
        <symbol id='i-puzzle' viewBox='0 0 24 24'>
          <path d='M15.4 4.2a2.4 2.4 0 1 0-4.8 0V6H7a1 1 0 0 0-1 1v3.6h1.8a2.4 2.4 0 1 1 0 4.8H6V19a1 1 0 0 0 1 1h3.6v-1.8a2.4 2.4 0 1 1 4.8 0V20H19a1 1 0 0 0 1-1v-3.6h-1.8a2.4 2.4 0 1 1 0-4.8H20V7a1 1 0 0 0-1-1h-3.6Z' />
        </symbol>
        <symbol id='i-down' viewBox='0 0 24 24'>
          <path d='m6 9 6 6 6-6' />
        </symbol>
        <symbol id='i-x' viewBox='0 0 24 24'>
          <path d='M18 6 6 18M6 6l12 12' />
        </symbol>
        <symbol id='i-eye' viewBox='0 0 24 24'>
          <path d='M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z' />
          <circle cx='12' cy='12' r='3' />
        </symbol>
        <symbol id='i-heart' viewBox='0 0 24 24'>
          <path d='M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z' />
        </symbol>
        <symbol id='i-mark' viewBox='0 0 24 24'>
          <path d='m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v16z' />
        </symbol>
        <symbol id='i-cart' viewBox='0 0 24 24'>
          <circle cx='8' cy='21' r='1' />
          <circle cx='19' cy='21' r='1' />
          <path d='M2.05 2.05h2l2.66 12.42a2 2 0 0 0 2 1.58h9.78a2 2 0 0 0 1.95-1.57l1.65-7.43H5.12' />
        </symbol>
        <symbol id='i-shield' viewBox='0 0 24 24'>
          <path d='M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z' />
          <path d='m9 12 2 2 4-4' />
        </symbol>
        <symbol id='i-undo' viewBox='0 0 24 24'>
          <path d='M3 12a9 9 0 1 0 3-6.7L3 8' />
          <path d='M3 3v5h5' />
        </symbol>
        <symbol id='i-music' viewBox='0 0 24 24'>
          <path d='M9 18V5l12-2v13' />
          <circle cx='6' cy='18' r='3' />
          <circle cx='18' cy='16' r='3' />
        </symbol>
        <symbol id='i-shirt' viewBox='0 0 24 24'>
          <path d='M20.38 3.46 16 2a4 4 0 0 1-8 0L3.62 3.46a2 2 0 0 0-1.34 2.23l.58 3.47a1 1 0 0 0 .99.84H6v10c0 1.1.9 2 2 2h8a2 2 0 0 0 2-2V10h2.15a1 1 0 0 0 .99-.84l.58-3.47a2 2 0 0 0-1.34-2.23z' />
        </symbol>
        <symbol id='i-crop' viewBox='0 0 24 24'>
          <path d='M6 2v14a2 2 0 0 0 2 2h14' />
          <path d='M18 22V8a2 2 0 0 0-2-2H2' />
        </symbol>
        <symbol id='i-hash' viewBox='0 0 24 24'>
          <path d='M4 9h16M4 15h16M10 3 8 21M16 3l-2 18' />
        </symbol>
        <symbol id='i-type' viewBox='0 0 24 24'>
          <path d='M4 7V4h16v3M9 20h6M12 4v16' />
        </symbol>
        <symbol id='i-zoom' viewBox='0 0 24 24'>
          <circle cx='11' cy='11' r='8' />
          <path d='m21 21-4.3-4.3M11 8v6M8 11h6' />
        </symbol>
        <symbol id='i-user' viewBox='0 0 24 24'>
          <circle cx='12' cy='8' r='4' />
          <path d='M4 21v-1a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v1' />
        </symbol>
        <symbol id='i-users' viewBox='0 0 24 24'>
          <path d='M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2' />
          <circle cx='9' cy='7' r='4' />
          <path d='M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75' />
        </symbol>
        <symbol id='i-subs' viewBox='0 0 24 24'>
          <rect x='2' y='5' width='20' height='14' rx='2' />
          <path d='M7 15h4M15 15h2M7 11h2M13 11h4' />
        </symbol>
        <symbol id='i-pointer' viewBox='0 0 24 24'>
          <path d='m4 4 7.07 17 2.51-7.39L21 11.07z' />
        </symbol>
        <symbol id='i-hand' viewBox='0 0 24 24'>
          <path d='M18 11V6a2 2 0 0 0-4 0v5M14 10V4a2 2 0 0 0-4 0v6M10 10.5V6a2 2 0 0 0-4 0v8' />
          <path d='M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.86-5.99-2.34l-3.6-3.6a2 2 0 0 1 2.83-2.82L7 15' />
        </symbol>
        <symbol id='i-copy' viewBox='0 0 24 24'>
          <rect x='9' y='9' width='11' height='11' rx='2' />
          <path d='M5 15V6a2 2 0 0 1 2-2h9' />
        </symbol>
        <symbol id='i-dl' viewBox='0 0 24 24'>
          <path d='M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3' />
        </symbol>
        <symbol id='i-menu' viewBox='0 0 24 24'>
          <path d='M4 7h16M4 12h16M4 17h16' />
        </symbol>
        <symbol id='i-monitor' viewBox='0 0 24 24'>
          <rect x='2' y='3' width='20' height='14' rx='2' />
          <path d='M8 21h8M12 17v4' />
        </symbol>
        <symbol id='i-clock' viewBox='0 0 24 24'>
          <circle cx='12' cy='12' r='9' />
          <path d='M12 7v5l3 2' />
        </symbol>
        <symbol id='i-wand' viewBox='0 0 24 24'>
          <path d='m21.64 3.64-1.28-1.28a1.21 1.21 0 0 0-1.72 0L2.36 18.64a1.21 1.21 0 0 0 0 1.72l1.28 1.28a1.2 1.2 0 0 0 1.72 0L21.64 5.36a1.2 1.2 0 0 0 0-1.72ZM14 7l3 3M5 6v4M19 14v4M10 2v2M7 8H3M21 16h-4M11 3H9' />
        </symbol>
        <symbol id='i-apple' viewBox='0 0 24 24'>
          <path d='M16.37 12.6c-.02-2.3 1.88-3.4 1.96-3.46-1.07-1.56-2.73-1.77-3.32-1.8-1.41-.14-2.76.83-3.47.83-.72 0-1.82-.81-2.99-.79-1.54.02-2.96.9-3.75 2.27-1.6 2.78-.41 6.89 1.15 9.14.76 1.1 1.67 2.34 2.86 2.3 1.15-.05 1.58-.74 2.97-.74 1.38 0 1.77.74 2.98.72 1.24-.02 2.02-1.12 2.77-2.23.87-1.28 1.23-2.52 1.25-2.58-.03-.01-2.4-.92-2.41-3.66zM14.1 5.86c.63-.77 1.06-1.83.94-2.89-.91.04-2.02.61-2.67 1.37-.58.67-1.09 1.76-.96 2.8 1.02.08 2.06-.52 2.69-1.28z' />
        </symbol>
        <symbol id='i-win' viewBox='0 0 24 24'>
          <path d='M3 5.5 10.5 4.4v7.1H3zM11.5 4.3 21 3v8.5h-9.5zM3 12.5h7.5v7.1L3 18.5zM11.5 12.5H21V21l-9.5-1.3z' />
        </symbol>
        <symbol id='i-phone' viewBox='0 0 24 24'>
          <rect x='7' y='2' width='10' height='20' rx='2' />
          <path d='M12 18h.01' />
        </symbol>
        <symbol id='i-ext' viewBox='0 0 24 24'>
          <path d='M7 17 17 7M9 7h8v8' />
        </symbol>
      </defs>
    </svg>
  )
}

export function Icon(props: {
  name: IconName
  className?: string
  filled?: boolean
  style?: React.CSSProperties
}) {
  const className = [
    'ico',
    props.filled ? 'ico-fill' : '',
    props.className ?? '',
  ]
    .filter(Boolean)
    .join(' ')
  return (
    <svg className={className} style={props.style} aria-hidden='true'>
      <use href={`#i-${props.name}`} />
    </svg>
  )
}
