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
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Settings2 } from 'lucide-react'
import type { FocusEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getChannelOps } from './api'
import { ChannelsDialogs } from './components/channels-dialogs'
import { ChannelsPrimaryButtons } from './components/channels-primary-buttons'
import { ChannelsProvider } from './components/channels-provider'
import { ChannelsTable } from './components/channels-table'

import './channels.css'

// Browser focus scrolling doesn't account for the sticky actions column.
function keepTableFocusVisible({
  currentTarget,
  target,
}: FocusEvent<HTMLDivElement>) {
  if (!currentTarget.contains(target) || !target.matches(':focus-visible')) {
    return
  }
  const cell = target.closest('td,th')
  if (!cell || cell.getAttribute('data-column-id') === 'actions') return

  const table = cell.closest('table')
  const scroller = table?.parentElement
  const actions = table?.querySelector('th[data-column-id=actions]')
  if (!scroller || !actions || scroller.scrollWidth <= scroller.clientWidth) {
    return
  }

  const bounds = target.getBoundingClientRect()
  const left = scroller.getBoundingClientRect().left + 4
  const right = actions.getBoundingClientRect().left - 4
  if (bounds.right > right) scroller.scrollLeft += bounds.right - right
  else if (bounds.left < left) scroller.scrollLeft -= left - bounds.left
}

export function Channels() {
  const { t } = useTranslation()
  const { isMobile, openMobile } = useSidebar()
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const channelOpsQuery = useQuery({
    queryKey: ['channel-ops'],
    queryFn: async () => requireServerSuccess(await getChannelOps()),
    retry: false,
    staleTime: 5 * 60 * 1000,
  })
  const retryTimes = channelOpsQuery.data?.data?.retry_times
  const retryLabel =
    typeof retryTimes === 'number' ? `${t('Max Retries')}: ${retryTimes}` : null
  let retryBadge = null
  if (retryLabel) {
    retryBadge = isRoot ? (
      <Tooltip>
        <TooltipTrigger
          render={
            <Link
              to='/system-settings/request-policies/$section'
              params={{ section: 'routing' }}
              className='focus-visible:ring-ring inline-flex min-h-9 shrink-0 items-center rounded-md outline-none focus-visible:ring-2 focus-visible:ring-inset max-sm:min-h-11'
              aria-label={`${retryLabel}, ${t('Retry Settings')}`}
            />
          }
        >
          <Badge variant='outline'>
            <span>{retryLabel}</span>
            <Settings2 data-icon='inline-end' />
          </Badge>
        </TooltipTrigger>
        <TooltipContent>
          <p>{t('Retry Settings')}</p>
        </TooltipContent>
      </Tooltip>
    ) : (
      <span className='text-muted-foreground min-w-0 flex-1 text-[12px] font-medium wrap-anywhere whitespace-normal'>
        {retryLabel}
      </span>
    )
  }

  return (
    <ChannelsProvider>
      <div
        data-channel-page
        className='contents'
        onFocusCapture={keepTableFocusVisible}
      >
        <SectionPageLayout fixedContent>
          <SectionPageLayout.Title>
            {isMobile && (
              <SidebarTrigger
                aria-haspopup='dialog'
                aria-expanded={openMobile}
              />
            )}
            <span
              data-channel-title
              className='flex min-w-0 flex-wrap items-center gap-2'
            >
              <span className='truncate'>{t('Channels')}</span>
              {retryBadge}
            </span>
          </SectionPageLayout.Title>
          <SectionPageLayout.Actions>
            <ChannelsPrimaryButtons />
          </SectionPageLayout.Actions>
          <SectionPageLayout.Content>
            <ChannelsTable />
          </SectionPageLayout.Content>
        </SectionPageLayout>
      </div>

      <ChannelsDialogs />
    </ChannelsProvider>
  )
}
