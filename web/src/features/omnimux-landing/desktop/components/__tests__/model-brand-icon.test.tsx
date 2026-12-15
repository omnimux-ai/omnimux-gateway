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
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { AgentBrandIcon, type AgentBrandKey } from '../cn/agent-brand-icon'
import { ModelBrandIcon } from '../cn/model-brand-icon'

describe('ModelBrandIcon', () => {
  it.each([
    ['Doubao.Color', 'Doubao'],
    ['OpenAI', 'OpenAI'],
    ['Gemini.Color', 'Gemini'],
    ['Qwen.Color', 'Qwen'],
    ['Minimax.Color', 'Minimax'],
    ['Grok', 'Grok'],
    ['Midjourney', 'Midjourney'],
    ['Suno', 'Suno'],
  ])('renders the static %s icon at the requested size', (icon, title) => {
    const { container } = render(<ModelBrandIcon icon={icon} size={18} />)
    expect(container.querySelector('svg')).toHaveAttribute('width', '18')
    expect(screen.getByTitle(title)).toBeInTheDocument()
  })

  it('renders nothing for an icon outside the landing whitelist', () => {
    const { container } = render(<ModelBrandIcon icon='Mistral' />)
    expect(container).toBeEmptyDOMElement()
  })
})

describe('AgentBrandIcon', () => {
  it.each([
    ['claude', 16],
    ['codex', 16],
    ['cursor', 18],
    ['workbuddy', 18],
    ['openclaw', 16],
  ] as const)(
    'renders a decorative vector mark for %s at %ipx',
    (brand: AgentBrandKey, size: number) => {
      const { container } = render(<AgentBrandIcon brand={brand} size={size} />)
      const svg = container.querySelector('svg')
      expect(svg).not.toBeNull()
      expect(svg).toHaveAttribute('width', String(size))
      expect(svg).toHaveAttribute('height', String(size))
      expect(svg).toHaveAttribute('aria-hidden', 'true')
    }
  )

  it('scopes internal SVG defs IDs uniquely across multiple WorkBuddy icons', () => {
    const { container } = render(
      <>
        <AgentBrandIcon brand='workbuddy' size={16} />
        <AgentBrandIcon brand='workbuddy' size={18} />
      </>
    )
    const ids = [...container.querySelectorAll('[id]')].map((el) => el.id)
    expect(ids.length).toBeGreaterThanOrEqual(8)
    expect(new Set(ids).size).toBe(ids.length)
  })
})
