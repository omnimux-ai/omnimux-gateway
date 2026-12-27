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
import { useQueryClient } from '@tanstack/react-query'
import {
  Plus,
  MoreHorizontal,
  Settings2,
  Trash2,
  Tags,
  TestTube,
  DollarSign,
  ListChecks,
  SortAsc,
  RefreshCw,
  ArrowUpFromLine,
} from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuCheckboxItem,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { useAuthStore } from '@/stores/auth-store'

import {
  handleDeleteAllDisabled,
  handleFixAbilities,
  handleTestAllChannels,
  handleUpdateAllBalances,
} from '../lib'
import { useChannels } from './channels-provider'

export function ChannelsPrimaryButtons() {
  const { t } = useTranslation()
  const {
    setOpen,
    setCurrentRow,
    enableTagMode,
    setEnableTagMode,
    idSort,
    setIdSort,
    batchMode,
    setBatchMode,
    upstream,
  } = useChannels()
  const queryClient = useQueryClient()
  const [showDeleteDialog, setShowDeleteDialog] = useState(false)
  const [showConsistencyDialog, setShowConsistencyDialog] = useState(false)
  const [isRepairingConsistency, setIsRepairingConsistency] = useState(false)
  const currentUser = useAuthStore((s) => s.auth.user)
  const canEditSensitive = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
  )

  const createReasonId = useId()
  const createDisabledReason = canEditSensitive
    ? undefined
    : t('No permission to perform this action')

  const handleTagModeToggle = (checked: boolean) => {
    localStorage.setItem('enable-tag-mode', String(checked))
    setEnableTagMode(checked)
  }

  const handleIdSortToggle = (checked: boolean) => {
    localStorage.setItem('channels-id-sort', String(checked))
    setIdSort(checked)
  }

  const channelOptions = [
    {
      id: 'batch',
      label: t('Batch Operations'),
      Icon: ListChecks,
      checked: batchMode,
      onCheckedChange: setBatchMode,
    },
    {
      id: 'tag',
      label: t('Tag Mode'),
      Icon: Tags,
      checked: enableTagMode,
      onCheckedChange: handleTagModeToggle,
    },
    {
      id: 'sort',
      label: t('Sort by ID'),
      Icon: SortAsc,
      checked: idSort,
      onCheckedChange: handleIdSortToggle,
    },
  ]

  return (
    <div
      data-channel-actions
      className='flex max-w-full min-w-0 flex-wrap items-center justify-end gap-2'
    >
      {channelOptions.map(({ id, label, Icon, checked, onCheckedChange }) => (
        <Button
          key={id}
          type='button'
          role='switch'
          variant='ghost'
          aria-checked={checked}
          onClick={() => onCheckedChange(!checked)}
          className='group/channel-switch border-border hidden h-auto min-h-(--channel-target) max-w-full gap-2 rounded-md px-3 py-1.5 whitespace-normal transition-[background-color,border-color,color,box-shadow,translate] motion-reduce:transition-none lg:flex'
        >
          <Icon className='text-muted-foreground' aria-hidden='true' />
          <span className='text-start wrap-anywhere'>{label}</span>
          <span
            aria-hidden='true'
            className='bg-input group-aria-checked/channel-switch:bg-primary dark:bg-input/80 dark:group-aria-checked/channel-switch:bg-primary pointer-events-none flex h-[18px] w-[32px] shrink-0 items-center rounded-full px-px transition-colors motion-reduce:transition-none'
          >
            <span className='bg-background dark:bg-foreground dark:group-aria-checked/channel-switch:bg-primary-foreground size-[16px] rounded-full transition-transform group-aria-checked/channel-switch:translate-x-[14px] motion-reduce:transition-none rtl:group-aria-checked/channel-switch:-translate-x-[14px]' />
          </span>
        </Button>
      ))}

      <div className='flex shrink-0 items-center gap-2'>
        {/* Create Channel */}
        <Tooltip>
          <TooltipTrigger
            render={
              <span
                className='focus-visible:ring-ring inline-flex rounded-md focus-visible:ring-2 focus-visible:outline-none'
                role={canEditSensitive ? undefined : 'group'}
                tabIndex={canEditSensitive ? undefined : 0}
                aria-label={
                  createDisabledReason
                    ? `${t('Create Channel')}, ${createDisabledReason}`
                    : undefined
                }
              />
            }
          >
            <Button
              onClick={() => {
                if (!canEditSensitive) return
                setCurrentRow(null)
                setOpen('create-channel')
              }}
              size='sm'
              disabled={!canEditSensitive}
              title={createDisabledReason}
              aria-describedby={canEditSensitive ? undefined : createReasonId}
              className='min-h-(--channel-target) max-sm:h-11'
            >
              <Plus className='h-4 w-4' />
              <span className='max-sm:hidden'>{t('Create Channel')}</span>
              <span className='sm:hidden'>{t('Create')}</span>
            </Button>
          </TooltipTrigger>
          {createDisabledReason && (
            <TooltipContent>{createDisabledReason}</TooltipContent>
          )}
        </Tooltip>
        {createDisabledReason && (
          <span id={createReasonId} hidden>
            {createDisabledReason}
          </span>
        )}

        {/* More Actions */}
        <DropdownMenu>
          <DropdownMenuTrigger
            aria-label={t('More actions')}
            render={
              <Button
                variant='outline'
                size='sm'
                className='min-h-(--channel-target) min-w-(--channel-target) max-sm:size-11'
              />
            }
          >
            <MoreHorizontal className='size-4' aria-hidden />
          </DropdownMenuTrigger>
          <DropdownMenuContent align='end' className='w-56'>
            {channelOptions.map(
              ({ id, label, Icon, checked, onCheckedChange }) => (
                <DropdownMenuCheckboxItem
                  key={id}
                  className='lg:hidden'
                  checked={checked}
                  onCheckedChange={onCheckedChange}
                >
                  <Icon className='mr-2 h-4 w-4' aria-hidden='true' />
                  {label}
                </DropdownMenuCheckboxItem>
              )
            )}

            <DropdownMenuSeparator className='lg:hidden' />

            <DropdownMenuItem
              onClick={() => {
                handleTestAllChannels(queryClient)
              }}
            >
              {t('Test All Channels')}
              <DropdownMenuShortcut>
                <TestTube className='h-4 w-4' />
              </DropdownMenuShortcut>
            </DropdownMenuItem>

            <DropdownMenuItem
              onClick={() => {
                handleUpdateAllBalances(queryClient)
              }}
            >
              {t('Update All Balances')}
              <DropdownMenuShortcut>
                <DollarSign className='h-4 w-4' />
              </DropdownMenuShortcut>
            </DropdownMenuItem>

            <DropdownMenuSeparator />

            <DropdownMenuItem
              onClick={() => upstream.detectAllUpdates()}
              disabled={upstream.detectAllLoading}
            >
              {t('Detect All Upstream Updates')}
              <DropdownMenuShortcut>
                <RefreshCw className='h-4 w-4' />
              </DropdownMenuShortcut>
            </DropdownMenuItem>

            <DropdownMenuItem
              onClick={() => upstream.applyAllUpdates()}
              disabled={upstream.applyAllLoading}
            >
              {t('Apply All Upstream Updates')}
              <DropdownMenuShortcut>
                <ArrowUpFromLine className='h-4 w-4' />
              </DropdownMenuShortcut>
            </DropdownMenuItem>

            <DropdownMenuSeparator />

            <DropdownMenuItem
              onSelect={(e) => {
                e.preventDefault()
                setShowConsistencyDialog(true)
              }}
            >
              {t('Repair Channel Consistency')}
              <DropdownMenuShortcut>
                <Settings2 className='h-4 w-4' />
              </DropdownMenuShortcut>
            </DropdownMenuItem>

            <DropdownMenuSeparator />

            <DropdownMenuItem
              onSelect={(e) => {
                e.preventDefault()
                if (!canEditSensitive) return
                setShowDeleteDialog(true)
              }}
              disabled={!canEditSensitive}
              className='text-destructive focus:text-destructive'
            >
              {t('Delete All Disabled')}
              <DropdownMenuShortcut>
                <Trash2 className='h-4 w-4' />
              </DropdownMenuShortcut>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      <ConfirmDialog
        open={showDeleteDialog}
        onOpenChange={setShowDeleteDialog}
        title={t('Delete All Disabled Channels?')}
        desc={t(
          'This will permanently delete all manually and automatically disabled channels. This action cannot be undone.'
        )}
        destructive
        handleConfirm={() => {
          if (!canEditSensitive) return
          handleDeleteAllDisabled(queryClient, (_count) => {
            // eslint-disable-next-line no-console
            console.log(`Deleted ${_count} channels`)
          })
          setShowDeleteDialog(false)
        }}
      />

      <ConfirmDialog
        open={showConsistencyDialog}
        onOpenChange={setShowConsistencyDialog}
        title={t('Repair channel consistency?')}
        desc={t(
          'This will rebuild the channel routing index from every channel configuration, including supported models, groups, priorities, and weights. Routing may be briefly incomplete while the rebuild is running. Continue?'
        )}
        confirmText={t('Repair')}
        isLoading={isRepairingConsistency}
        handleConfirm={async () => {
          setIsRepairingConsistency(true)
          try {
            await handleFixAbilities(queryClient, (_result) => {
              // eslint-disable-next-line no-console
              console.log('Repair channel consistency result:', _result)
            })
            setShowConsistencyDialog(false)
          } finally {
            setIsRepairingConsistency(false)
          }
        }}
      />
    </div>
  )
}
