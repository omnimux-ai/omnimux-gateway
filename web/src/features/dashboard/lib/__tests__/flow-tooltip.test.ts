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
import { DomTooltipHandler } from '@visactor/vchart'
import { afterEach, describe, expect, test, vi } from 'vitest'

import type { FlowQuotaDataItem } from '@/features/dashboard/types'

import { buildDashboardFlowData, buildFlowSankeySpec } from '../flow'

// VChart only enables its DOM tooltip when the environment has a 2D canvas,
// which jsdom lacks. The check runs once, when VChart is imported.
vi.hoisted(() => {
  HTMLCanvasElement.prototype.getContext = (() => ({
    isPointInPath: () => false,
    isPointInStroke: () => false,
  })) as unknown as HTMLCanvasElement['getContext']
})

interface TooltipRowInput {
  key: string
  value: string
}

// Names that users enter must be rendered as text in tooltip titles and content.
class TitleRenderingTooltipHandler extends DomTooltipHandler {
  renderTooltip(
    title: string,
    content: readonly TooltipRowInput[] = []
  ): HTMLElement {
    this._component = {
      getSpec: () => ({ className: 'vchart-tooltip-test' }),
    } as unknown as typeof this._component
    this._domStyle = {
      panel: {},
      row: {},
      title: {},
      shape: {},
      key: {},
      value: {},
    }
    this.initRootDom()
    this._updateDomStringByCol({
      title: { value: title },
      content: content.map((entry) => ({
        key: entry.key,
        value: entry.value,
      })),
    })
    return this.getRootDom()
  }
}

interface SankeySpecView {
  data: Array<{
    values: Array<{
      nodes: Array<Record<string, unknown>>
      links: Array<Record<string, unknown>>
    }>
  }>
  tooltip: {
    mark: {
      title: {
        value: (datum: Record<string, unknown>) => string
      }
    }
  }
}

function buildRow(tokenName: string): FlowQuotaDataItem {
  return {
    user_id: 1,
    username: 'alice',
    node_name: 'node-a',
    token_id: 11,
    token_name: tokenName,
    use_group: 'vip',
    channel_id: 101,
    channel_name: 'east',
    model_name: 'gpt-4.1',
    quota: 100,
    token_used: 40,
    count: 2,
  }
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('flow sankey tooltip', () => {
  test.each([
    { payload: '<b>token</b>', tag: 'b' },
    { payload: '<img src=x onerror="alert(1)">', tag: 'img' },
  ])(
    'renders HTML token name ($tag) in node tooltip title as text',
    ({ payload, tag }) => {
      const result = buildDashboardFlowData([buildRow(payload)], 'quota', {
        role: 'root',
      })
      const spec = buildFlowSankeySpec(
        result.flow,
        'Flow'
      ) as unknown as SankeySpecView
      const tokenNode = spec.data[0]?.values[0]?.nodes.find(
        (node) => node.key === 'token:11'
      )
      expect(tokenNode).toBeDefined()
      if (!tokenNode) return

      const title = spec.tooltip.mark.title.value(tokenNode)
      const root = new TitleRenderingTooltipHandler().renderTooltip(title)

      expect(root.querySelector(tag)).toBeNull()
      expect(root.textContent).toContain(payload)
    }
  )

  test('renders HTML endpoint names in link tooltip title as text', () => {
    const htmlPayload = '<img src=x onerror="alert(1)">'
    const result = buildDashboardFlowData([buildRow(htmlPayload)], 'quota', {
      role: 'root',
    })
    const spec = buildFlowSankeySpec(
      result.flow,
      'Flow'
    ) as unknown as SankeySpecView
    const tokenLink = spec.data[0]?.values[0]?.links.find(
      (link) => link.source === 'token:11' || link.target === 'token:11'
    )
    expect(tokenLink).toBeDefined()
    if (!tokenLink) return

    const title = spec.tooltip.mark.title.value(tokenLink)
    const root = new TitleRenderingTooltipHandler().renderTooltip(title)

    expect(root.querySelector('img')).toBeNull()
    expect(root.textContent).toContain(htmlPayload)
  })

  test('renders HTML key and value in tooltip content rows as text', () => {
    const htmlPayload = '<img src=x onerror="alert(1)">'
    const root = new TitleRenderingTooltipHandler().renderTooltip('Flow', [
      { key: htmlPayload, value: htmlPayload },
    ])

    expect(root.querySelector('img')).toBeNull()
    expect(root.textContent).toContain(htmlPayload)
  })
})
