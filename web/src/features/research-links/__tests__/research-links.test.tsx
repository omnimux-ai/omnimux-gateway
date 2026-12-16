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
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ResearchLinksPage } from '../index'
import type {
  ExploreTemplateOption,
  RegressionBatchResult,
  ResearchLinkAlertConfig,
  ResearchVideoImportEvent,
  ResearchVideoLink,
  ResearchVideoOverview,
} from '../types'

const SAMPLE_ALERT_CONFIG: ResearchLinkAlertConfig = {
  enabled: true,
  threshold_pct: 80,
  min_samples: 10,
  cooldown_min: 30,
  window_min: 30,
}

const SAMPLE_OVERVIEW: ResearchVideoOverview = {
  total_imports: 128,
  success_count: 112,
  failure_count: 16,
  success_rate: 87.5,
  unique_links: 42,
  unique_users: 31,
  remake_converts: 19,
  platform_stats: [
    {
      platform: 'douyin',
      total_imports: 80,
      success_count: 78,
      failure_count: 2,
      success_rate: 97.5,
    },
    {
      platform: 'instagram',
      total_imports: 48,
      success_count: 34,
      failure_count: 14,
      success_rate: 70.83,
    },
  ],
  error_stats: [{ error_code: 'upstream_blocked', count: 14 }],
  alert_config: SAMPLE_ALERT_CONFIG,
  active_alerts: [
    {
      platform: 'instagram',
      total_samples: 48,
      success_rate: 70.83,
      threshold_pct: 80,
    },
  ],
}

const SAMPLE_LINK: ResearchVideoLink = {
  id: 101,
  canonical_key: 'douyin:7412893045128940812',
  platform: 'douyin',
  video_id: '7412893045128940812',
  canonical_url: 'https://www.douyin.com/video/7412893045128940812',
  title: 'Runway Studio Dance Clip',
  author_handle: '@studio_lead',
  author_name: 'Studio Lead',
  duration_sec: 18,
  total_imports: 24,
  success_count: 24,
  failure_count: 0,
  unique_user_count: 12,
  remake_convert_count: 6,
  last_status: 'succeeded',
  last_error_code: '',
  first_seen_at: 1765800000,
  last_seen_at: 1765890000,
  ops_status: 'new',
  ops_note: '',
  linked_explore_surface: '',
  linked_explore_id: '',
  updated_at: 1765890000,
}

const SAMPLE_EVENTS: ResearchVideoImportEvent[] = [
  {
    id: 501,
    import_id: 'rvi_0123456789abcdef',
    user_id: 7,
    entry_point: 'gateway_research',
    platform: 'instagram',
    canonical_key: 'instagram:DgvENhohMuK',
    video_id: 'DgvENhohMuK',
    canonical_url: 'https://www.instagram.com/reel/DgvENhohMuK/',
    raw_host: 'www.instagram.com',
    status: 'failed',
    error_code: 'upstream_blocked',
    error_message: 'blocked by upstream',
    http_status: 503,
    latency_ms: 420,
    title: '',
    author_handle: '',
    duration_sec: 0,
    requested_quality: 'default',
    selected_quality: '',
    cost_usd: 0,
    request_id: 'req_fail_501',
    linked_task_id: '',
    client_surface: 'ios',
    app_version: '1.2.0',
    created_at: 1765891000,
  },
  {
    id: 502,
    import_id: 'rvi_abcdef0123456789',
    user_id: 8,
    entry_point: 'gateway_research',
    platform: 'douyin',
    canonical_key: 'douyin:7412893045128940812',
    video_id: '7412893045128940812',
    canonical_url: 'https://www.douyin.com/video/7412893045128940812',
    raw_host: 'www.douyin.com',
    status: 'succeeded',
    error_code: '',
    error_message: '',
    http_status: 200,
    latency_ms: 190,
    title: 'Runway Studio Dance Clip',
    author_handle: '@studio_lead',
    duration_sec: 18,
    requested_quality: 'default',
    selected_quality: 'hd',
    cost_usd: 0.01,
    request_id: 'req_ok_502',
    linked_task_id: 'vid_task_99',
    client_surface: 'ios',
    app_version: '1.2.0',
    created_at: 1765892000,
  },
]

const SAMPLE_TEMPLATES: ExploreTemplateOption[] = [
  {
    id: 'kpop_stage_01',
    title: 'Studio Spotlight Dance',
    category: 'dance',
    mode: 'motion',
  },
]

function renderResearchLinksPage() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
  return render(
    <QueryClientProvider client={client}>
      <ResearchLinksPage />
    </QueryClientProvider>
  )
}

function setupApiMock(overrides?: {
  failOverview?: boolean
  failLinkEvents?: boolean
  failAlertGet?: boolean
  patchEnvelopeSuccess?: boolean
}) {
  const getSpy = vi.spyOn(api, 'get').mockImplementation(async (url, cfg) => {
    if (url === '/api/research/admin/v1/overview') {
      if (overrides?.failOverview) {
        return { data: { success: false, message: 'overview error' } }
      }
      return { data: { success: true, data: SAMPLE_OVERVIEW } }
    }
    if (url === '/api/research/admin/v1/links') {
      return {
        data: {
          success: true,
          data: {
            items: [SAMPLE_LINK],
            total: 1,
            page: 1,
            page_size: 20,
          },
        },
      }
    }
    if (url === '/api/research/admin/v1/events') {
      const linkId = (cfg as { params?: { link_id?: number } } | undefined)
        ?.params?.link_id
      if (linkId && overrides?.failLinkEvents) {
        return { data: { success: false, message: 'events error' } }
      }
      const filtered = linkId
        ? SAMPLE_EVENTS.filter((e) => e.canonical_key === SAMPLE_LINK.canonical_key)
        : SAMPLE_EVENTS
      return {
        data: {
          success: true,
          data: {
            items: filtered,
            total: filtered.length,
            page: 1,
            page_size: 20,
          },
        },
      }
    }
    if (url === '/api/research/admin/v1/explore-templates') {
      return {
        data: {
          success: true,
          data: { surface: 'app', items: SAMPLE_TEMPLATES },
        },
      }
    }
    if (url === '/api/research/admin/v1/alert-config') {
      if (overrides?.failAlertGet) {
        return { data: { success: false, message: 'alert load failed' } }
      }
      return {
        data: {
          success: true,
          data: {
            ...SAMPLE_ALERT_CONFIG,
            enabled: false,
            threshold_pct: 75,
          },
        },
      }
    }
    return { data: { success: true, data: {} } }
  })

  const patchSpy = vi.spyOn(api, 'patch').mockImplementation(async (_url, body) => {
    if (overrides?.patchEnvelopeSuccess === false) {
      return { data: { success: false, message: 'permission denied' } }
    }
    const patch = body as Partial<ResearchVideoLink>
    return {
      data: {
        success: true,
        data: {
          ...SAMPLE_LINK,
          ...patch,
        },
      },
    }
  })

  const postSpy = vi.spyOn(api, 'post').mockImplementation(async (_url, body) => {
    const req = body as { mode: 'dry_run' | 'probe'; event_ids: number[] }
    const result: RegressionBatchResult = {
      mode: req.mode,
      total: req.event_ids.length,
      passed: req.event_ids.length,
      failed: 0,
      items: req.event_ids.map((id) => ({
        event_id: id,
        platform: 'instagram',
        canonical_url: 'https://www.instagram.com/reel/DgvENhohMuK/',
        prev_error_code: 'upstream_blocked',
        passed: true,
        message: req.mode === 'probe' ? 'upstream extraction succeeded' : 'rule validation passed',
        latency_ms: 42,
      })),
    }
    return { data: { success: true, data: result } }
  })

  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (_url, body) => {
    return {
      data: {
        success: true,
        data: body as ResearchLinkAlertConfig,
      },
    }
  })

  return { getSpy, patchSpy, postSpy, putSpy }
}

afterEach(() => {
  vi.restoreAllMocks()
})

it('renders overview KPIs, active anomaly alerts, and saves link review + Explore template mapping', async () => {
  const { patchSpy } = setupApiMock()
  const user = userEvent.setup()
  renderResearchLinksPage()

  expect(await screen.findByText('128')).toBeInTheDocument()
  expect(screen.getByText('87.5%')).toBeInTheDocument()
  expect(
    screen.getByText('Platform extraction success rate dropped below threshold')
  ).toBeInTheDocument()
  expect(await screen.findByText('Runway Studio Dance Clip')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Review' }))

  const sheet = await screen.findByRole('dialog')
  expect(within(sheet).getByText('Imported Link Review')).toBeInTheDocument()

  const tplTrigger = within(sheet).getByRole('combobox', {
    name: 'Linked Explore template',
  })
  await user.click(tplTrigger)
  const tplOption = await screen.findByRole('option', {
    name: 'Studio Spotlight Dance (dance)',
  })
  await user.click(tplOption)

  const noteInput = within(sheet).getByLabelText('Reviewer note')
  await user.type(noteInput, 'Adopted into explore presets')
  await user.click(within(sheet).getByRole('button', { name: 'Save review' }))

  await waitFor(() => expect(patchSpy).toHaveBeenCalledTimes(1))
  expect(patchSpy).toHaveBeenCalledWith(
    '/api/research/admin/v1/links/101',
    expect.objectContaining({
      ops_note: 'Adopted into explore presets',
      linked_explore_surface: 'app',
      linked_explore_id: 'kpop_stage_01',
    })
  )
})

it('runs dry-run immediately and requires explicit two-step confirmation for Live Probe', async () => {
  const { postSpy } = setupApiMock()
  const user = userEvent.setup()
  renderResearchLinksPage()

  await user.click(screen.getByRole('tab', { name: 'Import Events' }))
  await screen.findByText('vid_task_99')

  const selectEvt501 = screen.getByRole('checkbox', {
    name: 'Select event 501',
  })
  await user.click(selectEvt501)

  await user.click(screen.getByRole('button', { name: 'Dry-Run Regression' }))
  await waitFor(() => expect(postSpy).toHaveBeenCalledTimes(1))
  expect(postSpy).toHaveBeenNthCalledWith(1, '/api/research/admin/v1/regression', {
    mode: 'dry_run',
    event_ids: [501],
  })

  const resultDialog = await screen.findByRole('dialog')
  expect(
    within(resultDialog).getByText('Dry-Run Regression Results')
  ).toBeInTheDocument()
  await user.click(
    within(resultDialog).getAllByRole('button', { name: 'Close' })[0]
  )

  // Clicking Live Probe opens confirmation dialog without calling the API yet.
  await user.click(screen.getByRole('button', { name: 'Live Probe' }))
  expect(postSpy).toHaveBeenCalledTimes(1)

  const confirmDialog = await screen.findByRole('alertdialog')
  expect(
    within(confirmDialog).getByText('Confirm Live Upstream Probe')
  ).toBeInTheDocument()

  await user.click(
    within(confirmDialog).getByRole('button', { name: 'Run Live Probe' })
  )
  await waitFor(() => expect(postSpy).toHaveBeenCalledTimes(2))
  expect(postSpy).toHaveBeenNthCalledWith(2, '/api/research/admin/v1/regression', {
    mode: 'probe',
    confirm_probe: true,
    event_ids: [501],
  })
})

it('loads live alert config on dialog open and updates via PUT /api/research/admin/v1/alert-config', async () => {
  const { getSpy, putSpy } = setupApiMock()
  const user = userEvent.setup()
  renderResearchLinksPage()

  await screen.findByText('128')
  await user.click(screen.getByRole('button', { name: 'Alert Rules' }))

  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('Extraction Alert Rules')).toBeInTheDocument()
  const thresholdInput = (await within(dialog).findByLabelText(
    'Success rate threshold (%)'
  )) as HTMLInputElement
  expect(thresholdInput.value).toBe('75')
  expect(getSpy).toHaveBeenCalledWith('/api/research/admin/v1/alert-config')

  await user.clear(thresholdInput)
  await user.type(thresholdInput, '85')

  await user.click(within(dialog).getByRole('button', { name: 'Save settings' }))
  await waitFor(() => expect(putSpy).toHaveBeenCalledTimes(1))
  expect(putSpy).toHaveBeenCalledWith(
    '/api/research/admin/v1/alert-config',
    expect.objectContaining({
      enabled: false,
      threshold_pct: 85,
      min_samples: 10,
      cooldown_min: 30,
      window_min: 30,
    })
  )
})

it('shows ErrorState without zeroed KPIs when overview fails, disables alert Save on error, and rejects success:false PATCH', async () => {
  const { patchSpy } = setupApiMock({
    failOverview: true,
    failLinkEvents: true,
    failAlertGet: true,
    patchEnvelopeSuccess: false,
  })
  const user = userEvent.setup()
  renderResearchLinksPage()

  expect(
    await screen.findByText('Failed to load imported video link metrics.')
  ).toBeInTheDocument()
  expect(screen.queryByText('Total Imports')).not.toBeInTheDocument()

  // Alert Rules dialog keeps Save disabled if live config fetch failed.
  await user.click(screen.getByRole('button', { name: 'Alert Rules' }))
  const alertDialog = await screen.findByRole('dialog')
  await within(alertDialog).findByRole('button', { name: 'Retry' })
  expect(
    within(alertDialog).getByRole('button', { name: 'Save settings' })
  ).toBeDisabled()
  await user.click(within(alertDialog).getByRole('button', { name: 'Cancel' }))

  // Detail sheet displays ErrorState for failed events query and handles success:false PATCH without closing.
  await user.click(await screen.findByRole('button', { name: 'Review' }))
  const sheet = await screen.findByRole('dialog')
  expect(await within(sheet).findByRole('button', { name: 'Retry' })).toBeInTheDocument()
  expect(
    within(sheet).queryByText('No intake events recorded')
  ).not.toBeInTheDocument()

  await user.click(within(sheet).getByRole('button', { name: 'Save review' }))
  await waitFor(() => expect(patchSpy).toHaveBeenCalledTimes(1))
  expect(screen.getByText('Imported Link Review')).toBeInTheDocument()
})
