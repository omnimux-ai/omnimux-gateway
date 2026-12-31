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
import { useTranslation } from 'react-i18next'

import {
  IconDiscord,
  IconGithub,
  IconLinuxDo,
  IconTelegram,
  IconWeChat,
} from '@/assets/brand-icons'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { useOAuthLogin } from '../hooks/use-oauth-login'
import type { SystemStatus } from '../types'

type OAuthProvidersProps = {
  status: SystemStatus | null
  disabled?: boolean
  className?: string
  onWeChatLogin?: () => void
  isWeChatLoading?: boolean
  redirectTo?: string
  showDivider?: boolean
}

type ProviderButton = {
  key: string
  label: string
  shortLabel: string
  onClick: () => void
  icon?: ReactNode
  disabled?: boolean
}

export function OAuthProviders({
  status,
  disabled = false,
  className,
  onWeChatLogin,
  isWeChatLoading = false,
  redirectTo,
  showDivider = true,
}: OAuthProvidersProps) {
  const { t } = useTranslation()
  const {
    isLoading,
    githubButtonText,
    githubButtonDisabled,
    handleGitHubLogin,
    handleDiscordLogin,
    handleOIDCLogin,
    handleLinuxDOLogin,
    handleTelegramLogin,
    handleWeChatOpenWebLogin,
    handleCustomOAuthLogin,
  } = useOAuthLogin(status, redirectTo)

  const providerButtons: ProviderButton[] = []
  const wechatOpenWebEnabled = Boolean(
    status?.wechat_open_web_enabled ?? status?.data?.wechat_open_web_enabled
  )

  if (wechatOpenWebEnabled) {
    providerButtons.push({
      key: 'wechat-open',
      label: t('Continue with WeChat'),
      shortLabel: t('WeChat'),
      onClick: handleWeChatOpenWebLogin,
      icon: (
        <IconWeChat
          className='h-4 w-4 shrink-0 text-emerald-500'
          aria-hidden='true'
        />
      ),
    })
  } else if (status?.wechat_login && onWeChatLogin) {
    providerButtons.push({
      key: 'wechat',
      label: t('Continue with WeChat'),
      shortLabel: t('WeChat'),
      onClick: onWeChatLogin,
      icon: <IconWeChat className='h-4 w-4 shrink-0' />,
      disabled: isWeChatLoading,
    })
  }

  if (status?.github_oauth) {
    providerButtons.push({
      key: 'github',
      label: githubButtonText || t('Continue with GitHub'),
      shortLabel: 'GitHub',
      onClick: handleGitHubLogin,
      icon: <IconGithub className='h-4 w-4 shrink-0' />,
      disabled: githubButtonDisabled,
    })
  }

  if (status?.discord_oauth) {
    providerButtons.push({
      key: 'discord',
      label: t('Continue with Discord'),
      shortLabel: 'Discord',
      onClick: handleDiscordLogin,
      icon: <IconDiscord className='h-4 w-4 shrink-0' />,
    })
  }

  if (status?.oidc_enabled) {
    const oidcDisplayName = status.oidc_display_name?.trim() || 'OIDC'
    providerButtons.push({
      key: 'oidc',
      label: t('Continue with {{name}}', {
        name: oidcDisplayName,
      }),
      shortLabel: oidcDisplayName,
      onClick: handleOIDCLogin,
    })
  }

  if (status?.linuxdo_oauth) {
    providerButtons.push({
      key: 'linuxdo',
      label: t('Continue with LinuxDO'),
      shortLabel: 'LinuxDO',
      onClick: handleLinuxDOLogin,
      icon: <IconLinuxDo className='h-4 w-4 shrink-0' />,
    })
  }

  if (status?.telegram_oauth) {
    providerButtons.push({
      key: 'telegram',
      label: t('Continue with Telegram'),
      shortLabel: 'Telegram',
      onClick: handleTelegramLogin,
      icon: <IconTelegram data-icon='inline-start' />,
    })
  }

  // Custom OAuth providers
  const customProviders = status?.custom_oauth_providers
  if (customProviders && customProviders.length > 0) {
    for (const provider of customProviders) {
      providerButtons.push({
        key: `custom-${provider.slug}`,
        label: t('Continue with {{name}}', { name: provider.name }),
        shortLabel: provider.name,
        onClick: () => handleCustomOAuthLogin(provider),
      })
    }
  }

  if (providerButtons.length === 0) return null

  const isSingle = providerButtons.length === 1
  let gridClass = 'grid grid-cols-2 gap-2 sm:grid-cols-3'
  if (providerButtons.length === 2 || providerButtons.length === 4) {
    gridClass = 'grid grid-cols-2 gap-2'
  } else if (providerButtons.length === 3) {
    gridClass = 'grid grid-cols-3 gap-2'
  }

  return (
    <div className={cn('space-y-3', className)}>
      {showDivider && (
        <div className='relative'>
          <div className='absolute inset-0 flex items-center'>
            <span className='w-full border-t' />
          </div>
          <div className='relative flex justify-center text-xs'>
            <span className='bg-background text-muted-foreground px-3'>
              {t('Or')}
            </span>
          </div>
        </div>
      )}

      {isSingle ? (
        <Button
          key={providerButtons[0].key}
          variant='outline'
          type='button'
          disabled={disabled || isLoading || providerButtons[0].disabled}
          onClick={providerButtons[0].onClick}
          className='border-border bg-card text-foreground hover:bg-muted h-11 w-full justify-center gap-2 rounded-full text-sm font-medium'
        >
          {providerButtons[0].icon}
          {providerButtons[0].label}
        </Button>
      ) : (
        <div className={gridClass}>
          {providerButtons.map(
            ({
              key,
              label,
              shortLabel,
              onClick,
              icon,
              disabled: extraDisabled,
            }) => (
              <Button
                key={key}
                variant='outline'
                type='button'
                aria-label={label}
                disabled={disabled || isLoading || extraDisabled}
                onClick={onClick}
                className='border-border bg-card text-foreground hover:bg-muted h-11 w-full min-w-0 justify-center gap-1.5 rounded-full px-2.5 text-sm font-medium'
              >
                {icon}
                <span className='truncate'>{shortLabel}</span>
              </Button>
            )
          )}
        </div>
      )}
    </div>
  )
}
