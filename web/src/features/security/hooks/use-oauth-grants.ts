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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  listEligibleOAuthApiTokens,
  listOAuthGrants,
  revokeOAuthGrant,
  updateOAuthGrant,
  type OAuthGrantUpdate,
} from '../api'

export function useOAuthGrants(loadEligibleTokens: boolean) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const controllerRef = useRef<AbortController | null>(null)

  useEffect(() => {
    return () => {
      controllerRef.current?.abort()
      controllerRef.current = null
    }
  }, [userId])

  const list = useQuery({
    queryKey: ['security', 'oauth-grants', 'list', userId],
    queryFn: listOAuthGrants,
    retry: false,
  })

  const eligibleTokens = useQuery({
    queryKey: ['security', 'oauth-grants', 'eligible-tokens', userId],
    queryFn: listEligibleOAuthApiTokens,
    enabled: loadEligibleTokens,
    retry: false,
  })

  const invalidate = useCallback(
    () =>
      queryClient.invalidateQueries({
        queryKey: ['security', 'oauth-grants', 'list'],
      }),
    [queryClient]
  )

  const updateMutation = useMutation({
    mutationFn: async (params: {
      grantId: string
      input: OAuthGrantUpdate
    }) => {
      controllerRef.current?.abort()
      const controller = new AbortController()
      controllerRef.current = controller
      return updateOAuthGrant(params.grantId, params.input, controller.signal)
    },
    onSuccess: async () => {
      toast.success(t('Client limits updated'))
      await invalidate()
    },
    onError: (error: Error) => {
      if (!controllerRef.current?.signal.aborted) {
        handleServerError(error)
      }
    },
  })

  const revokeMutation = useMutation({
    mutationFn: async (grantId: string) => {
      controllerRef.current?.abort()
      const controller = new AbortController()
      controllerRef.current = controller
      await revokeOAuthGrant(grantId, controller.signal)
    },
    onSuccess: async () => {
      toast.success(t('Client authorization revoked'))
      await invalidate()
    },
    onError: (error: Error) => {
      if (!controllerRef.current?.signal.aborted) {
        handleServerError(error)
      }
    },
  })

  const update = useCallback(
    async (grantId: string, input: OAuthGrantUpdate): Promise<boolean> => {
      try {
        await updateMutation.mutateAsync({ grantId, input })
        return true
      } catch {
        return false
      }
    },
    [updateMutation]
  )

  const revoke = useCallback(
    async (grantId: string): Promise<boolean> => {
      try {
        await revokeMutation.mutateAsync(grantId)
        return true
      } catch {
        return false
      }
    },
    [revokeMutation]
  )

  return {
    list,
    eligibleTokens,
    pending: updateMutation.isPending || revokeMutation.isPending,
    update,
    revoke,
  }
}
