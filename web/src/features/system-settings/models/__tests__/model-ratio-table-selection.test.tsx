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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ModelRatioVisualEditor } from '../model-ratio-visual-editor'

let client: QueryClient | undefined

afterEach(() => {
  client?.clear()
  localStorage.clear()
  window.getSelection()?.removeAllRanges()
  vi.restoreAllMocks()
})

async function renderEditor() {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/pricing') {
      return { data: { success: true, data: [], vendors: [] } }
    }
    return { data: { success: true, data: {} } }
  })
  const modelRatio = JSON.stringify({
    'gpt-4.1-mini': 0.2,
    'claude-sonnet': 1.5,
  })
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client = queryClient
  const view = render(
    <QueryClientProvider client={client}>
      <ModelRatioVisualEditor
        savedModelPrice='{}'
        savedModelRatio={modelRatio}
        savedCacheRatio='{}'
        savedCreateCacheRatio='{}'
        savedCompletionRatio='{}'
        savedImageRatio='{}'
        savedAudioRatio='{}'
        savedAudioCompletionRatio='{}'
        savedBillingMode='{}'
        savedBillingExpr='{}'
        modelPrice='{}'
        modelRatio={modelRatio}
        cacheRatio='{}'
        createCacheRatio='{}'
        completionRatio='{}'
        imageRatio='{}'
        audioRatio='{}'
        audioCompletionRatio='{}'
        billingMode='{}'
        billingExpr='{}'
        onChange={vi.fn()}
        onSave={vi.fn()}
        isSaving={false}
      />
    </QueryClientProvider>
  )
  // The real page has pricing metadata loaded long before the user drags over
  // a model name, so settle the pricing query before interacting.
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
  return view
}

// A drag-select ends with mousedown/mouseup inside the row and the browser
// then fires `click` on the row. Only that final `click` is dispatched here so
// the text selection created by the drag is still active when the row opens
// the editor.
it('keeps the drag-selected model name highlighted when the row click opens the editor', async () => {
  await renderEditor()
  const row = await screen.findByRole('row', { name: /gpt-4\.1-mini/ })
  const nameCell = within(row).getByText('gpt-4.1-mini')
  window.getSelection()?.selectAllChildren(nameCell)
  expect(String(window.getSelection())).toBe('gpt-4.1-mini')

  fireEvent.click(nameCell)

  expect(
    await screen.findByRole('region', { name: 'Edit model pricing' })
  ).toBeInTheDocument()
  expect(nameCell).toBeInTheDocument()
  expect(String(window.getSelection())).toBe('gpt-4.1-mini')
})

it('keeps other rows mounted when a different model is opened for editing', async () => {
  await renderEditor()
  const targetRow = await screen.findByRole('row', { name: /gpt-4\.1-mini/ })
  const otherName = within(
    screen.getByRole('row', { name: /claude-sonnet/ })
  ).getByText('claude-sonnet')

  fireEvent.click(within(targetRow).getByText('gpt-4.1-mini'))

  expect(
    await screen.findByRole('region', { name: 'Edit model pricing' })
  ).toBeInTheDocument()
  expect(otherName).toBeInTheDocument()
})

it('filters models into Standard expression, Task expression, and Pending migration without deprecated options', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/pricing') {
      return {
        data: {
          success: true,
          data: [
            {
              model_name: 'magi-2',
              quota_type: 0,
              model_ratio: 1,
              completion_ratio: 1,
              enable_groups: ['default'],
              billing_mode: 'tiered_expr',
              billing_expr: 'tier("base", u("seconds") * 0.08)',
              billing_usage_schema: {
                seconds: { type: 'number', unit: 'second' },
              },
            },
          ],
          vendors: [],
        },
      }
    }
    return { data: { success: true, data: {} } }
  })
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client = queryClient
  render(
    <QueryClientProvider client={queryClient}>
      <ModelRatioVisualEditor
        savedModelPrice='{"legacy-model":0.11}'
        savedModelRatio='{}'
        savedCacheRatio='{}'
        savedCreateCacheRatio='{}'
        savedCompletionRatio='{}'
        savedImageRatio='{}'
        savedAudioRatio='{}'
        savedAudioCompletionRatio='{}'
        savedBillingMode='{"gpt-4.1-mini":"tiered_expr","magi-2":"tiered_expr"}'
        savedBillingExpr='{"gpt-4.1-mini":"tier(\"base\", p * 0.4 + c * 1.6)","magi-2":"tier(\"base\", u(\"seconds\") * 0.08)"}'
        modelPrice='{"legacy-model":0.11}'
        modelRatio='{}'
        cacheRatio='{}'
        createCacheRatio='{}'
        completionRatio='{}'
        imageRatio='{}'
        audioRatio='{}'
        audioCompletionRatio='{}'
        billingMode='{"gpt-4.1-mini":"tiered_expr","magi-2":"tiered_expr"}'
        billingExpr='{"gpt-4.1-mini":"tier(\"base\", p * 0.4 + c * 1.6)","magi-2":"tier(\"base\", u(\"seconds\") * 0.08)"}'
        onChange={vi.fn()}
        onSave={vi.fn()}
        isSaving={false}
      />
    </QueryClientProvider>
  )
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
  const user = userEvent.setup()
  const modeFilter = screen
    .getAllByRole('button', { name: 'Mode' })
    .find((button) => button.getAttribute('aria-haspopup') === 'dialog')
  if (!modeFilter) throw new Error('Expected Mode filter button')
  await user.click(modeFilter)
  expect(screen.queryByText('Per-token (deprecated)')).not.toBeInTheDocument()
  expect(screen.queryByText('Per-request (deprecated)')).not.toBeInTheDocument()

  await user.click(screen.getByRole('option', { name: /Task expression/ }))
  expect(screen.getByRole('row', { name: /magi-2/ })).toBeInTheDocument()
  expect(
    screen.queryByRole('row', { name: /gpt-4\.1-mini/ })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('row', { name: /legacy-model/ })
  ).not.toBeInTheDocument()

  await user.click(screen.getByRole('option', { name: /Clear filters/ }))
  await user.click(screen.getByRole('option', { name: /Pending migration/ }))
  expect(screen.getByRole('row', { name: /legacy-model/ })).toBeInTheDocument()
  expect(screen.queryByRole('row', { name: /magi-2/ })).not.toBeInTheDocument()

  await user.click(screen.getByRole('option', { name: /Clear filters/ }))
  await user.click(screen.getByRole('option', { name: /Standard expression/ }))
  expect(screen.getByRole('row', { name: /gpt-4\.1-mini/ })).toBeInTheDocument()
  expect(screen.queryByRole('row', { name: /magi-2/ })).not.toBeInTheDocument()
})
