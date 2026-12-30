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

import type { ReactNode } from 'react'

import type { StylingViewModeId } from '../types'

interface Props {
  mode: StylingViewModeId
}

const VW = 160
const VH = 100
const GAP = 3
const PAD = 4
const INNER_W = VW - PAD * 2
const INNER_H = VH - PAD * 2

const BG_CELL = 'rgba(255,255,255,0.06)'
const BG_HEAD = 'rgba(255,255,255,0.12)'
const BG_DETAIL = 'rgba(255,255,255,0.04)'
const BG_WHITE = 'rgba(255,255,255,0.92)'
const LINE_DARK = 'rgba(255,255,255,0.18)'
const LINE_LIGHT = 'rgba(24,24,27,0.14)'
const SWATCHES = ['#f4f4f5', '#d4d4d8', '#a1a1aa', '#71717a', '#3f3f46']

function HeadGlyph(props: {
  cx: number
  cy: number
  size: number
  light?: boolean
}) {
  const s = props.size
  const fill = props.light ? '#18181b' : 'rgba(255,255,255,0.88)'
  const neck = props.light ? '#27272a' : 'rgba(255,255,255,0.72)'
  const r = s * 0.22
  const headY = props.cy - s * 0.17
  const shTop = props.cy + s * 0.09
  const shBot = props.cy + s * 0.36
  const shW = s * 0.34
  const d =
    `M ${props.cx - r * 0.44} ${headY + r * 0.85} ` +
    `L ${props.cx - r * 0.44} ${shTop + s * 0.04} ` +
    `C ${props.cx - shW * 0.9} ${shTop + s * 0.05}, ${props.cx - shW} ${shTop + s * 0.18}, ${props.cx - shW} ${shBot} ` +
    `L ${props.cx + shW} ${shBot} ` +
    `C ${props.cx + shW} ${shTop + s * 0.18}, ${props.cx + shW * 0.9} ${shTop + s * 0.05}, ${props.cx + r * 0.44} ${shTop + s * 0.04} ` +
    `L ${props.cx + r * 0.44} ${headY + r * 0.85} Z`
  return (
    <g>
      <circle cx={props.cx} cy={headY} r={r} fill={fill} />
      <path d={d} fill={neck} />
    </g>
  )
}

function HeadlessBodyGlyph(props: {
  cx: number
  y: number
  h: number
  cellW: number
  light?: boolean
}) {
  const stroke = props.light ? '#27272a' : 'rgba(255,255,255,0.76)'
  const fill = props.light ? 'rgba(24,24,27,0.16)' : 'rgba(255,255,255,0.14)'
  const guide = props.light ? 'rgba(24,24,27,0.28)' : 'rgba(255,255,255,0.26)'
  const topHeadroom = props.y + props.h * 0.24
  const maxHalfW = props.cellW * 0.36
  const torsoW = Math.min(props.h * 0.14, maxHalfW / 1.18)
  const hipW = torsoW * 0.82
  const waistY = topHeadroom + props.h * 0.28
  const hipY = topHeadroom + props.h * 0.36
  const botY = props.y + props.h * 0.92
  const cutHalf = torsoW * 0.34
  const guideHalf = Math.min(torsoW * 1.12, maxHalfW)
  const d =
    `M ${props.cx - cutHalf} ${topHeadroom} ` +
    `L ${props.cx + cutHalf} ${topHeadroom} ` +
    `L ${props.cx + torsoW} ${topHeadroom + props.h * 0.05} ` +
    `L ${props.cx + torsoW * 1.18} ${waistY + props.h * 0.05} ` +
    `L ${props.cx + torsoW * 0.88} ${waistY + props.h * 0.05} ` +
    `L ${props.cx + torsoW * 0.72} ${topHeadroom + props.h * 0.13} ` +
    `L ${props.cx + torsoW * 0.62} ${waistY} ` +
    `L ${props.cx + hipW} ${hipY} ` +
    `L ${props.cx + hipW * 0.82} ${botY} ` +
    `L ${props.cx + hipW * 0.22} ${botY} ` +
    `L ${props.cx} ${hipY + props.h * 0.08} ` +
    `L ${props.cx - hipW * 0.22} ${botY} ` +
    `L ${props.cx - hipW * 0.82} ${botY} ` +
    `L ${props.cx - hipW} ${hipY} ` +
    `L ${props.cx - torsoW * 0.62} ${waistY} ` +
    `L ${props.cx - torsoW * 0.72} ${topHeadroom + props.h * 0.13} ` +
    `L ${props.cx - torsoW * 0.88} ${waistY + props.h * 0.05} ` +
    `L ${props.cx - torsoW * 1.18} ${waistY + props.h * 0.05} ` +
    `L ${props.cx - torsoW} ${topHeadroom + props.h * 0.05} Z`
  return (
    <g>
      <line
        x1={props.cx - guideHalf}
        y1={topHeadroom}
        x2={props.cx + guideHalf}
        y2={topHeadroom}
        stroke={guide}
        strokeWidth={Math.max(0.7, props.h * 0.015)}
        strokeDasharray='2 2'
      />
      <path
        d={d}
        fill={fill}
        stroke={stroke}
        strokeWidth={Math.max(0.8, Math.min(1.4, torsoW * 0.1))}
        strokeLinejoin='round'
      />
    </g>
  )
}

function GarmentGlyph(props: { x: number; y: number; w: number; h: number }) {
  const cx = props.x + props.w / 2
  const cy = props.y + props.h / 2
  const gw = Math.min(props.w, props.h) * 0.42
  const gh = Math.min(props.w, props.h) * 0.56
  const d =
    `M ${cx - gw * 0.5} ${cy - gh * 0.45} ` +
    `L ${cx + gw * 0.5} ${cy - gh * 0.45} ` +
    `L ${cx + gw * 0.85} ${cy - gh * 0.12} ` +
    `L ${cx + gw * 0.52} ${cy + gh * 0.08} ` +
    `L ${cx + gw * 0.65} ${cy + gh * 0.48} ` +
    `L ${cx - gw * 0.65} ${cy + gh * 0.48} ` +
    `L ${cx - gw * 0.52} ${cy + gh * 0.08} ` +
    `L ${cx - gw * 0.85} ${cy - gh * 0.12} Z`
  return (
    <path
      d={d}
      fill='rgba(255,255,255,0.22)'
      stroke='rgba(255,255,255,0.52)'
      strokeWidth={1}
      strokeLinejoin='round'
    />
  )
}

function Cell(props: {
  x: number
  y: number
  w: number
  h: number
  fill: string
  stroke?: string
  rx?: number
}) {
  return (
    <rect
      x={props.x}
      y={props.y}
      width={props.w}
      height={props.h}
      rx={props.rx ?? 2}
      fill={props.fill}
      stroke={props.stroke ?? LINE_DARK}
      strokeWidth={1}
    />
  )
}

function renderSchematic(mode: StylingViewModeId): ReactNode {
  if (mode === 'portrait') {
    return (
      <>
        <Cell x={PAD} y={PAD} w={INNER_W} h={INNER_H} fill={BG_HEAD} rx={3} />
        <HeadGlyph
          cx={PAD + INNER_W / 2}
          cy={PAD + INNER_H / 2}
          size={Math.min(INNER_W, INNER_H) * 0.74}
        />
      </>
    )
  }

  if (mode === 'multiview_6') {
    const cw = (INNER_W - GAP * 2) / 3
    const ch = (INNER_H - GAP) / 2
    return [0, 1, 2].map((c) => {
      const x = PAD + c * (cw + GAP)
      const by = PAD + ch + GAP
      return (
        <g key={c}>
          <Cell x={x} y={PAD} w={cw} h={ch} fill={BG_HEAD} />
          <HeadGlyph
            cx={x + cw / 2}
            cy={PAD + ch * 0.56}
            size={Math.min(cw, ch) * 0.78}
          />
          <Cell x={x} y={by} w={cw} h={ch} fill={BG_CELL} />
          <HeadlessBodyGlyph
            cx={x + cw / 2}
            y={by + 1}
            h={ch - 3}
            cellW={cw}
          />
        </g>
      )
    })
  }

  if (mode === 'outfit_sheet') {
    const leftW = INNER_W * 0.56 - GAP / 2
    const rightX = PAD + leftW + GAP
    const rightW = INNER_W - leftW - GAP
    const bw = (leftW - GAP * 2) / 3
    const swH = 16
    const gridH = INNER_H - swH - GAP
    const dw = (rightW - GAP) / 2
    const dh = (gridH - GAP) / 2
    const sy = PAD + gridH + GAP
    const dotGap = (rightW - 12) / 5
    return (
      <>
        {[0, 1, 2].map((c) => {
          const x = PAD + c * (bw + GAP)
          return (
            <g key={`b-${c}`}>
              <Cell x={x} y={PAD} w={bw} h={INNER_H} fill={BG_CELL} />
              <HeadlessBodyGlyph
                cx={x + bw / 2}
                y={PAD + 4}
                h={INNER_H - 8}
                cellW={bw}
              />
            </g>
          )
        })}
        {[0, 1].map((r) =>
          [0, 1].map((c) => {
            const gx = rightX + c * (dw + GAP)
            const gy = PAD + r * (dh + GAP)
            return (
              <g key={`g-${r}-${c}`}>
                <Cell x={gx} y={gy} w={dw} h={dh} fill={BG_DETAIL} />
                <GarmentGlyph x={gx} y={gy} w={dw} h={dh} />
              </g>
            )
          })
        )}
        <Cell x={rightX} y={sy} w={rightW} h={swH} fill={BG_DETAIL} />
        {SWATCHES.map((color, i) => (
          <rect
            key={color}
            x={rightX + 6 + i * dotGap + 1}
            y={sy + 4}
            width={Math.max(4, dotGap - 2)}
            height={swH - 8}
            rx={2}
            fill={color}
          />
        ))}
      </>
    )
  }

  if (mode === 'grey_studio_4') {
    const leftW = INNER_W * 0.36 - GAP / 2
    const rightX = PAD + leftW + GAP
    const rightW = INNER_W - leftW - GAP
    const bw = (rightW - GAP * 2) / 3
    return (
      <>
        <Cell x={PAD} y={PAD} w={leftW} h={INNER_H} fill={BG_HEAD} />
        <HeadGlyph
          cx={PAD + leftW / 2}
          cy={PAD + INNER_H * 0.54}
          size={Math.min(leftW, INNER_H) * 0.85}
        />
        {[0, 1, 2].map((c) => {
          const x = rightX + c * (bw + GAP)
          return (
            <g key={c}>
              <Cell x={x} y={PAD} w={bw} h={INNER_H} fill={BG_CELL} />
              <HeadlessBodyGlyph
                cx={x + bw / 2}
                y={PAD + 4}
                h={INNER_H - 8}
                cellW={bw}
              />
            </g>
          )
        })}
      </>
    )
  }

  if (mode === 'white_grid_6') {
    const colW = (INNER_W - GAP * 5) / 6
    return [0, 1, 2, 3, 4, 5].map((c) => {
      const x = PAD + c * (colW + GAP)
      return (
        <g key={c}>
          <Cell
            x={x}
            y={PAD}
            w={colW}
            h={INNER_H}
            fill={BG_WHITE}
            stroke={LINE_LIGHT}
            rx={1.5}
          />
          {c < 3 ? (
            <HeadlessBodyGlyph
              cx={x + colW / 2}
              y={PAD + 6}
              h={INNER_H - 12}
              cellW={colW}
              light
            />
          ) : (
            <HeadGlyph
              cx={x + colW / 2}
              cy={PAD + INNER_H * 0.52}
              size={Math.min(colW, INNER_H) * 0.8}
              light
            />
          )}
        </g>
      )
    })
  }

  if (mode === 'classic_sheet') {
    const col1W = INNER_W * 0.24
    const col3W = INNER_W * 0.24
    const col2W = INNER_W - col1W - col3W - GAP * 2
    const c2X = PAD + col1W + GAP
    const bw = (col2W - GAP * 2) / 3
    const c3X = c2X + col2W + GAP
    const dh = (INNER_H - GAP * 2) / 3
    const barY = PAD + INNER_H * 0.66
    return (
      <>
        <Cell
          x={PAD}
          y={PAD}
          w={col1W}
          h={INNER_H}
          fill='rgba(255,255,255,0.09)'
        />
        <HeadGlyph
          cx={PAD + col1W / 2}
          cy={PAD + INNER_H * 0.36}
          size={Math.min(col1W, INNER_H * 0.55) * 0.8}
        />
        {[0, 1, 2, 3].map((b) => {
          const swGap = (col1W - 8) / 4
          return (
            <rect
              key={b}
              x={PAD + 4 + b * swGap + 1}
              y={barY + 4}
              width={Math.max(4, swGap - 2)}
              height={12}
              rx={2}
              fill={SWATCHES[b]}
            />
          )
        })}
        {[0, 1, 2].map((c) => {
          const x = c2X + c * (bw + GAP)
          return (
            <g key={`c-${c}`}>
              <Cell x={x} y={PAD} w={bw} h={INNER_H} fill={BG_CELL} />
              <HeadlessBodyGlyph
                cx={x + bw / 2}
                y={PAD + 5}
                h={INNER_H - 10}
                cellW={bw}
              />
            </g>
          )
        })}
        {[0, 1, 2].map((r) => {
          const gy = PAD + r * (dh + GAP)
          return (
            <g key={`d-${r}`}>
              <Cell
                x={c3X}
                y={gy}
                w={col3W}
                h={dh}
                fill={r === 0 ? BG_HEAD : BG_DETAIL}
              />
              {r === 0 ? (
                <HeadGlyph
                  cx={c3X + col3W / 2}
                  cy={gy + dh * 0.56}
                  size={Math.min(col3W, dh) * 0.78}
                />
              ) : (
                <GarmentGlyph x={c3X} y={gy} w={col3W} h={dh} />
              )}
            </g>
          )
        })}
      </>
    )
  }

  if (mode === 'dual_sheet') {
    const cw = (INNER_W - GAP) / 2
    const rx = PAD + cw + GAP
    return (
      <>
        <Cell x={PAD} y={PAD} w={cw} h={INNER_H} fill={BG_HEAD} />
        <HeadGlyph
          cx={PAD + cw / 2}
          cy={PAD + INNER_H * 0.54}
          size={Math.min(cw, INNER_H) * 0.72}
        />
        <Cell x={rx} y={PAD} w={cw} h={INNER_H} fill={BG_CELL} />
        <HeadlessBodyGlyph
          cx={rx + cw / 2}
          y={PAD + 3}
          h={INNER_H - 6}
          cellW={cw}
        />
      </>
    )
  }

  if (mode === 'turnaround_3') {
    const cw = (INNER_W - GAP * 2) / 3
    return [0, 1, 2].map((c) => {
      const x = PAD + c * (cw + GAP)
      return (
        <g key={c}>
          <Cell x={x} y={PAD} w={cw} h={INNER_H} fill={BG_CELL} />
          <HeadlessBodyGlyph
            cx={x + cw / 2}
            y={PAD + 3}
            h={INNER_H - 6}
            cellW={cw}
          />
        </g>
      )
    })
  }

  if (mode === 'multiview_8') {
    const topH = INNER_H * 0.56 - GAP / 2
    const botY = PAD + topH + GAP
    const botH = INNER_H - topH - GAP
    const tw = (INNER_W - GAP * 4) / 5
    const bw = (INNER_W - GAP * 2) / 3
    return (
      <>
        {[0, 1, 2, 3, 4].map((c) => {
          const x = PAD + c * (tw + GAP)
          return (
            <g key={`t-${c}`}>
              <Cell x={x} y={PAD} w={tw} h={topH} fill={BG_CELL} />
              <HeadlessBodyGlyph
                cx={x + tw / 2}
                y={PAD + 1}
                h={topH - 2}
                cellW={tw}
              />
            </g>
          )
        })}
        {[0, 1, 2].map((c) => {
          const x = PAD + c * (bw + GAP)
          return (
            <g key={`b-${c}`}>
              <Cell x={x} y={botY} w={bw} h={botH} fill={BG_HEAD} />
              <HeadGlyph
                cx={x + bw / 2}
                cy={botY + botH * 0.54}
                size={Math.min(bw, botH) * 0.78}
              />
            </g>
          )
        })}
      </>
    )
  }

  // expression_4
  const cw = (INNER_W - GAP) / 2
  const ch = (INNER_H - GAP) / 2
  return [0, 1].map((r) =>
    [0, 1].map((c) => {
      const x = PAD + c * (cw + GAP)
      const y = PAD + r * (ch + GAP)
      return (
        <g key={`${r}-${c}`}>
          <Cell x={x} y={y} w={cw} h={ch} fill={BG_HEAD} />
          <HeadGlyph
            cx={x + cw / 2}
            cy={y + ch * 0.54}
            size={Math.min(cw, ch) * 0.74}
          />
        </g>
      )
    })
  )
}

export function ViewModePreview(props: Props) {
  return (
    <svg
      viewBox={`0 0 ${VW} ${VH}`}
      xmlns='http://www.w3.org/2000/svg'
      aria-hidden='true'
      focusable='false'
    >
      {renderSchematic(props.mode)}
    </svg>
  )
}
