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
import { createFileRoute, redirect, useNavigate } from '@tanstack/react-router'
import { useEffect } from 'react'
import z from 'zod'

import { ModelDetails } from '@/features/pricing/components/model-details'
import { useStatus } from '@/hooks/use-status'
import {
  getModuleAccessFromStatus,
  getOptimisticModuleAccess,
} from '@/lib/nav-modules'
import { useAuthStore } from '@/stores/auth-store'

const modelDetailsSearchSchema = z.object({
  search: z.string().optional(),
  sort: z.string().optional(),
  vendor: z.string().optional(),
  group: z.string().optional(),
  quotaType: z.string().optional(),
  endpointType: z.string().optional(),
  tag: z.string().optional(),
  tokenUnit: z.enum(['M', 'K']).optional(),
  view: z.enum(['card', 'table']).optional().catch(undefined),
  rechargePrice: z.boolean().optional(),
  prompt: z.string().optional(),
})

export const Route = createFileRoute('/pricing/$modelId/')({
  validateSearch: modelDetailsSearchSchema,
  beforeLoad: ({ context, location }) => {
    const access = getOptimisticModuleAccess(context.queryClient, 'pricing')
    if (!access.enabled) {
      throw redirect({ to: '/' })
    }
    if (access.requireAuth) {
      const { auth } = useAuthStore.getState()
      if (!auth.user) {
        throw redirect({
          to: '/sign-in',
          search: { redirect: location.href },
        })
      }
    }
  },
  component: ModelDetailsRoute,
})

function ModelDetailsRoute() {
  const navigate = useNavigate()
  const { status, loading } = useStatus()
  const isAuthenticated = Boolean(useAuthStore((state) => state.auth.user))
  const hasResolvedAccess = Boolean(!loading && status)
  const access = hasResolvedAccess
    ? getModuleAccessFromStatus(status, 'pricing')
    : null
  const accessEnabled = access?.enabled ?? true
  const accessRequireAuth = access?.requireAuth ?? false
  const blocked =
    hasResolvedAccess &&
    (!accessEnabled || (accessRequireAuth && !isAuthenticated))

  useEffect(() => {
    if (!hasResolvedAccess) return
    if (!accessEnabled) {
      void navigate({ to: '/', replace: true })
      return
    }
    if (accessRequireAuth && !isAuthenticated) {
      void navigate({
        to: '/sign-in',
        search: {
          redirect: `${window.location.pathname}${window.location.search}`,
        },
        replace: true,
      })
    }
  }, [
    hasResolvedAccess,
    accessEnabled,
    accessRequireAuth,
    navigate,
    isAuthenticated,
  ])

  if (blocked) return null
  return <ModelDetails />
}
