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
import { Menu as MenuPrimitive } from '@base-ui/react/menu'
import { Link } from '@tanstack/react-router'
import { useEffect, useState } from 'react'

import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import type { DownloadCtaIntent } from '@/lib/download-cta'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { docsQuickstartUrl, museherLandingUrl } from '../../../lib/landing-urls'
import { AGENT_PATHS, type AgentLocale } from '../../agent/content'
import { LANDING_LANGS, useLanding } from '../../i18n/context'
import {
  STANDALONE_TOOL_PATHS,
  TOOL_PATHS,
  TOOLS_HUB_PATHS,
  type ToolLocale,
} from '../../tools/content'
import { CnAccountMenu } from './account-menu'
import type { IconName } from './data'
import { useDownload } from './download-context'
import { Icon } from './icons'
import { CnLangMenu } from './lang-menu'
import { CnSignOutDialog } from './sign-out'

export type CnNavLinkKey =
  | 'home'
  | 'models'
  | 'tools'
  | 'ext'
  | 'pricing'
  | 'resources'

const NAV_DOWNLOAD_INTENT: DownloadCtaIntent = {
  cta_id: 'nav_download',
  cta_position: 'header',
  cta_variant: 'nav',
}

type NavLinkMeta = {
  href: string
  key: CnNavLinkKey
  icon?: IconName
  route?: boolean
}

const LINK_META: readonly NavLinkMeta[] = [
  { href: '#top', key: 'home' },
  { href: '#models', key: 'models' },
  { href: '#tools', key: 'tools' },
  { href: '#ext', key: 'ext', icon: 'puzzle' },
  { href: '/pricing', key: 'pricing', route: true },
  // Rendered as a menu, not an anchor: `href` only satisfies the shared shape.
  { href: '#resources', key: 'resources' },
]

/**
 * `anchorBase` prefixes the in-page anchors so pages other than the homepage
 * (the tool pages pass `/`) link back to the homepage sections; `current`
 * marks the active entry.
 */
export function CnNav(props: { anchorBase?: string; current?: CnNavLinkKey }) {
  const anchorBase = props.anchorBase ?? ''
  const current = props.current ?? 'home'
  const anchorHref = (href: string) => {
    if (!anchorBase || href.startsWith('/')) return href
    return href === '#top' ? anchorBase : `${anchorBase}${href}`
  }
  const [scrolled, setScrolled] = useState(false)
  const [sheetOpen, setSheetOpen] = useState(false)
  const [toolsOpen, setToolsOpen] = useState(false)
  const [resourcesOpen, setResourcesOpen] = useState(false)
  const [signOutOpen, setSignOutOpen] = useState(false)
  const { open, downloadDirect, release } = useDownload()
  const user = useAuthStore((state) => state.auth.user)
  const isWalletVisible = useIsSidebarModuleVisible('/wallet')
  const isSecurityVisible = useIsSidebarModuleVisible('/security')
  const isSuperAdmin = user?.role === ROLE.SUPER_ADMIN
  const { lang, setLang, copy } = useLanding()
  const nav = copy.nav
  const linkLabel = (key: CnNavLinkKey) => nav[key]
  const toolsMenu = nav.toolsMenu
  // Both TikTok tools and Agent entry pages carry all six landing languages.
  const toolLocale: ToolLocale = lang
  const agentLocale: AgentLocale = lang
  const toolGroups: {
    title: string
    column: 'left' | 'right'
    links: {
      href: string
      label: string
      icon: IconName
      external?: boolean
    }[]
  }[] = [
    {
      title: toolsMenu.agentGroup,
      column: 'left',
      links: [
        {
          href: AGENT_PATHS[agentLocale].mcp,
          label: toolsMenu.mcp,
          icon: 'link',
        },
        {
          href: AGENT_PATHS[agentLocale].cli,
          label: toolsMenu.cli,
          icon: 'term',
        },
        {
          href: AGENT_PATHS[agentLocale].skills,
          label: toolsMenu.skills,
          icon: 'spark',
        },
      ],
    },
    {
      title: toolsMenu.mobileGroup,
      column: 'left',
      links: [
        {
          href: museherLandingUrl(lang),
          label: toolsMenu.mobileApp,
          icon: 'phone',
          external: true,
        },
      ],
    },
    {
      title: toolsMenu.group,
      column: 'right',
      links: [
        {
          href: TOOL_PATHS[toolLocale].video,
          label: toolsMenu.video,
          icon: 'video',
        },
        {
          href: TOOL_PATHS[toolLocale].photo,
          label: toolsMenu.photo,
          icon: 'img',
        },
        {
          href: TOOL_PATHS[toolLocale].transcript,
          label: toolsMenu.transcript,
          icon: 'subs',
        },
        {
          href: TOOL_PATHS[toolLocale].avatar,
          label: toolsMenu.avatar,
          icon: 'user',
        },
        {
          href: STANDALONE_TOOL_PATHS[toolLocale].safeZone,
          label: toolsMenu.safeZone,
          icon: 'crop',
        },
        {
          href: STANDALONE_TOOL_PATHS[toolLocale].aiImageGenerator,
          label: toolsMenu.aiImageGenerator,
          icon: 'img',
        },
        {
          href: STANDALONE_TOOL_PATHS[toolLocale].virtualTryOn,
          label: toolsMenu.virtualTryOn,
          icon: 'shirt',
        },
        {
          href: '/influencer',
          label: toolsMenu.aiInfluencer,
          icon: 'user',
        },
        {
          href: STANDALONE_TOOL_PATHS[toolLocale].complianceTagger,
          label: toolsMenu.complianceTagger,
          icon: 'shield',
        },
        {
          href: TOOLS_HUB_PATHS[toolLocale],
          label: toolsMenu.allTools,
          icon: 'grid',
        },
      ],
    },
  ]
  const leftToolGroups = toolGroups.filter((group) => group.column === 'left')
  const rightToolGroups = toolGroups.filter((group) => group.column === 'right')
  const resourcesMenu = nav.resourcesMenu
  const blogPaths: Partial<Record<AgentLocale, string>> = {
    'zh-CN': '/blog/zh',
    ja: '/blog/ja',
  }
  const blogHref = blogPaths[lang] ?? '/blog'
  // The resource destinations used to sit only in the footer. The header
  // now carries them so they are reachable without scrolling to the bottom.
  const resourceLinks: {
    href: string
    label: string
    icon: IconName
    external?: boolean
    fullPage?: boolean
  }[] = [
    {
      href: '/inspiration',
      label: resourcesMenu.inspiration,
      icon: 'bulb' as IconName,
    },
    {
      href: blogHref,
      label: resourcesMenu.blog,
      icon: 'mark' as IconName,
      fullPage: true,
    },
    {
      href: docsQuickstartUrl(lang),
      label: resourcesMenu.docs,
      icon: 'book' as IconName,
      external: true,
    },
  ]
  const [portalRoot, setPortalRoot] = useState<HTMLElement | null>(null)
  useEffect(() => {
    setPortalRoot(document.querySelector<HTMLElement>('.omc'))
  }, [])
  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 8)
    onScroll()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])
  useEffect(() => {
    if (!sheetOpen) return
    setToolsOpen(false)
    setResourcesOpen(false)
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setSheetOpen(false)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => {
      document.body.style.overflow = previousOverflow
      window.removeEventListener('keydown', onKeyDown)
    }
  }, [sheetOpen])
  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return
    const mq = window.matchMedia('(max-width: 1020px)')
    const syncDesktopMenus = () => {
      if (mq.matches) {
        setToolsOpen(false)
        setResourcesOpen(false)
      } else {
        setSheetOpen(false)
      }
    }
    syncDesktopMenus()
    mq.addEventListener('change', syncDesktopMenus)
    return () => mq.removeEventListener('change', syncDesktopMenus)
  }, [])

  return (
    <>
      <header className={`nav${scrolled ? ' scrolled' : ''}`}>
        <div className='nav-in'>
          <a
            className='brand'
            href={anchorHref('#top')}
            aria-label={nav.brandAria}
          >
            <img src='/logo.svg' alt='' />
            <b>OmniMux</b>
            <small>{nav.brand}</small>
          </a>
          <nav className='nav-links' aria-label={nav.navAria}>
            {LINK_META.map((link) => {
              if (link.route) {
                return (
                  <Link key={link.key} to='/pricing'>
                    {linkLabel(link.key)}
                  </Link>
                )
              }
              if (link.key === 'tools') {
                return (
                  <MenuPrimitive.Root
                    key={link.key}
                    modal={false}
                    open={toolsOpen}
                    onOpenChange={setToolsOpen}
                  >
                    <MenuPrimitive.Trigger
                      render={
                        <button
                          type='button'
                          aria-current={
                            current === 'tools' ? 'page' : undefined
                          }
                        />
                      }
                    >
                      {linkLabel(link.key)}
                      <svg
                        className='ico ico-caret'
                        viewBox='0 0 24 24'
                        aria-hidden='true'
                      >
                        <path d='m6 9 6 6 6-6' />
                      </svg>
                    </MenuPrimitive.Trigger>
                    {portalRoot && (
                      <MenuPrimitive.Portal container={portalRoot}>
                        <MenuPrimitive.Positioner
                          className='cn-menupos'
                          align='start'
                          side='bottom'
                          sideOffset={10}
                        >
                          <MenuPrimitive.Popup
                            className='cn-usermenu cn-toolsmenu'
                            aria-label={toolsMenu.aria}
                          >
                            <div className='cn-toolsmenu-col cn-toolsmenu-col-left'>
                              {leftToolGroups.map((group) => (
                                <div
                                  key={group.title}
                                  className='cn-toolsmenu-section'
                                >
                                  <div className='cn-toolsmenu-group'>
                                    {group.title}
                                  </div>
                                  {group.links.map((tool) =>
                                    tool.external ? (
                                      <MenuPrimitive.Item
                                        key={tool.href}
                                        className='cn-item'
                                        render={
                                          <a
                                            href={tool.href}
                                            target='_blank'
                                            rel='noopener noreferrer'
                                          >
                                            <Icon name={tool.icon} />
                                            <span>{tool.label}</span>
                                            <Icon
                                              name='ext'
                                              className='cn-item-ext'
                                            />
                                          </a>
                                        }
                                      />
                                    ) : (
                                      <MenuPrimitive.Item
                                        key={tool.href}
                                        className='cn-item'
                                        render={
                                          <Link to={tool.href}>
                                            <Icon name={tool.icon} />
                                            {tool.label}
                                          </Link>
                                        }
                                      />
                                    )
                                  )}
                                </div>
                              ))}
                            </div>
                            <div className='cn-toolsmenu-col cn-toolsmenu-col-right'>
                              {rightToolGroups.map((group) => (
                                <div
                                  key={group.title}
                                  className='cn-toolsmenu-section'
                                >
                                  <div className='cn-toolsmenu-group'>
                                    {group.title}
                                  </div>
                                  {group.links.map((tool) => (
                                    <MenuPrimitive.Item
                                      key={tool.href}
                                      className='cn-item'
                                      render={
                                        <Link to={tool.href}>
                                          <Icon name={tool.icon} />
                                          {tool.label}
                                        </Link>
                                      }
                                    />
                                  ))}
                                </div>
                              ))}
                            </div>
                          </MenuPrimitive.Popup>
                        </MenuPrimitive.Positioner>
                      </MenuPrimitive.Portal>
                    )}
                  </MenuPrimitive.Root>
                )
              }
              if (link.key === 'resources') {
                return (
                  <MenuPrimitive.Root
                    key={link.key}
                    modal={false}
                    open={resourcesOpen}
                    onOpenChange={setResourcesOpen}
                  >
                    <MenuPrimitive.Trigger render={<button type='button' />}>
                      {linkLabel(link.key)}
                      <svg
                        className='ico ico-caret'
                        viewBox='0 0 24 24'
                        aria-hidden='true'
                      >
                        <path d='m6 9 6 6 6-6' />
                      </svg>
                    </MenuPrimitive.Trigger>
                    {portalRoot && (
                      <MenuPrimitive.Portal container={portalRoot}>
                        <MenuPrimitive.Positioner
                          className='cn-menupos'
                          align='start'
                          side='bottom'
                          sideOffset={10}
                        >
                          <MenuPrimitive.Popup
                            className='cn-usermenu cn-resourcesmenu'
                            aria-label={resourcesMenu.aria}
                          >
                            {resourceLinks.map((item) =>
                              item.external || item.fullPage ? (
                                <MenuPrimitive.Item
                                  key={item.href}
                                  className='cn-item'
                                  render={
                                    <a
                                      href={item.href}
                                      target={
                                        item.external ? '_blank' : undefined
                                      }
                                      rel={
                                        item.external
                                          ? 'noopener noreferrer'
                                          : undefined
                                      }
                                    >
                                      <Icon name={item.icon} />
                                      {item.label}
                                    </a>
                                  }
                                />
                              ) : (
                                <MenuPrimitive.Item
                                  key={item.href}
                                  className='cn-item'
                                  render={
                                    <Link to={item.href}>
                                      <Icon name={item.icon} />
                                      {item.label}
                                    </Link>
                                  }
                                />
                              )
                            )}
                          </MenuPrimitive.Popup>
                        </MenuPrimitive.Positioner>
                      </MenuPrimitive.Portal>
                    )}
                  </MenuPrimitive.Root>
                )
              }
              return (
                <a
                  key={link.key}
                  href={anchorHref(link.href)}
                  aria-current={link.key === current ? 'page' : undefined}
                >
                  {link.icon ? <Icon name={link.icon} /> : null}
                  {linkLabel(link.key)}
                </a>
              )
            })}
          </nav>
          <div className='nav-end'>
            <CnLangMenu />
            <button
              className='btn btn-sm btn-ghost'
              type='button'
              disabled={release.status === 'unavailable'}
              title={
                release.status === 'unavailable'
                  ? copy.download.unavailable
                  : undefined
              }
              onClick={() => {
                if (!downloadDirect(NAV_DOWNLOAD_INTENT)) {
                  open(undefined, NAV_DOWNLOAD_INTENT)
                }
              }}
            >
              <Icon name='dl' />
              <span>{nav.download}</span>
            </button>
            {user ? (
              <CnAccountMenu onSignOut={() => setSignOutOpen(true)} />
            ) : (
              <Link className='btn btn-sm btn-ghost login' to='/sign-in'>
                {nav.login}
              </Link>
            )}
            <button
              className='menu-btn'
              type='button'
              aria-label={nav.menuOpen}
              aria-expanded={sheetOpen}
              aria-controls='cn-sheet'
              onClick={() => setSheetOpen((value) => !value)}
            >
              <Icon name='menu' />
            </button>
          </div>
        </div>
      </header>
      <div className={`sheet${sheetOpen ? ' open' : ''}`} id='cn-sheet'>
        {LINK_META.map((link) => {
          if (link.key === 'resources') {
            return (
              <div className='sheet-group' key={link.key}>
                <span className='sheet-group-h'>{linkLabel(link.key)}</span>
                {resourceLinks.map((item) =>
                  item.external || item.fullPage ? (
                    <a
                      key={item.href}
                      href={item.href}
                      target={item.external ? '_blank' : undefined}
                      rel={item.external ? 'noopener noreferrer' : undefined}
                      onClick={() => setSheetOpen(false)}
                    >
                      {item.label}
                    </a>
                  ) : (
                    <Link
                      key={item.href}
                      to={item.href}
                      onClick={() => setSheetOpen(false)}
                    >
                      {item.label}
                    </Link>
                  )
                )}
              </div>
            )
          }
          if (link.route) {
            return (
              <Link
                key={link.key}
                to='/pricing'
                onClick={() => setSheetOpen(false)}
              >
                {linkLabel(link.key)}
              </Link>
            )
          }
          if (link.key !== 'tools') {
            return (
              <a
                key={link.key}
                href={anchorHref(link.href)}
                onClick={() => setSheetOpen(false)}
              >
                {linkLabel(link.key)}
              </a>
            )
          }
          return (
            <div key={link.key}>
              {toolGroups.map((group) => (
                <div className='sheet-group' key={group.title}>
                  <span className='sheet-group-h'>{group.title}</span>
                  {group.links.map((tool) =>
                    tool.external ? (
                      <a
                        key={tool.href}
                        href={tool.href}
                        target='_blank'
                        rel='noopener noreferrer'
                        onClick={() => setSheetOpen(false)}
                      >
                        {tool.label}
                      </a>
                    ) : (
                      <Link
                        key={tool.href}
                        to={tool.href}
                        onClick={() => setSheetOpen(false)}
                      >
                        {tool.label}
                      </Link>
                    )
                  )}
                </div>
              ))}
            </div>
          )
        })}
        {user ? (
          <>
            <Link to='/influencer' onClick={() => setSheetOpen(false)}>
              {nav.account.dashboard}
            </Link>
            <Link to='/profile' onClick={() => setSheetOpen(false)}>
              {nav.account.profile}
            </Link>
            {isSecurityVisible && (
              <Link to='/security' onClick={() => setSheetOpen(false)}>
                {nav.account.security}
              </Link>
            )}
            {isWalletVisible && (
              <Link to='/wallet' onClick={() => setSheetOpen(false)}>
                {nav.account.wallet}
              </Link>
            )}
            {isSuperAdmin && (
              <Link
                to='/system-settings/site/$section'
                params={{ section: 'system-info' }}
                onClick={() => setSheetOpen(false)}
              >
                {nav.account.systemSettings}
              </Link>
            )}
            <button
              type='button'
              className='sheet-signout'
              onClick={() => {
                setSheetOpen(false)
                setSignOutOpen(true)
              }}
            >
              {nav.account.signOut}
            </button>
          </>
        ) : (
          <Link to='/sign-in' onClick={() => setSheetOpen(false)}>
            {nav.login}
          </Link>
        )}
        <div className='sheet-langs' role='group' aria-label={nav.langTitle}>
          {LANDING_LANGS.map((option) => (
            <button
              key={option.code}
              type='button'
              className={option.code === lang ? 'on' : undefined}
              lang={option.htmlLang}
              onClick={() => setLang(option.code)}
            >
              {option.label}
            </button>
          ))}
        </div>
      </div>
      <CnSignOutDialog open={signOutOpen} onOpenChange={setSignOutOpen} />
    </>
  )
}
