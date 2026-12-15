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
import { useState } from 'react'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { Icon } from '../../components/cn/icons'
import {
  AGENT_SKILLS,
  findAgentHost,
  formatHostSkillInstall,
  type AgentHostId,
  type AgentPageContent,
  type AgentSkillId,
} from '../content'

type CatalogFilter = 'core' | 'library' | 'all'

/** Interactive 20-skill flat catalog browser (9 Core + 11 Library). */
export function AgentSkillCatalog(props: {
  page: AgentPageContent
  hostId: AgentHostId
}) {
  const page = props.page
  const host = findAgentHost(props.hostId)
  const [filter, setFilter] = useState<CatalogFilter>('core')
  const [selectedId, setSelectedId] = useState<AgentSkillId>('omnimux')
  const { copyToClipboard, copiedText } = useCopyToClipboard({ notify: false })

  const visibleSkills = AGENT_SKILLS.filter(
    (skill) => filter === 'all' || skill.tier === filter
  )
  const activeSkill =
    visibleSkills.find((skill) => skill.id === selectedId) ??
    visibleSkills[0] ??
    AGENT_SKILLS[0]

  const installCommand =
    activeSkill.tier === 'core'
      ? formatHostSkillInstall(host)
      : formatHostSkillInstall(host, activeSkill.id)

  const filters: { key: CatalogFilter; label: string }[] = [
    { key: 'core', label: page.catalogTabs.core },
    { key: 'library', label: page.catalogTabs.library },
    { key: 'all', label: page.catalogTabs.all },
  ]

  return (
    <div className='agent-catalog'>
      <div className='agent-catalog-bar'>
        <div
          className='agent-tabs'
          role='tablist'
          aria-label={page.catalogTitle}
        >
          {filters.map((item) => (
            <button
              key={item.key}
              type='button'
              role='tab'
              aria-selected={item.key === filter}
              onClick={() => {
                setFilter(item.key)
                const nextList = AGENT_SKILLS.filter(
                  (skill) => item.key === 'all' || skill.tier === item.key
                )
                if (
                  nextList.length > 0 &&
                  !nextList.some((skill) => skill.id === selectedId)
                ) {
                  setSelectedId(nextList[0].id)
                }
              }}
            >
              {item.label}
            </button>
          ))}
        </div>
      </div>

      <div className='agent-catalog-layout'>
        <div className='agent-skill-grid'>
          {visibleSkills.map((skill) => {
            const summary = page.skillSummaries[skill.id]
            return (
              <button
                key={skill.id}
                type='button'
                className='agent-skill-btn'
                aria-pressed={skill.id === activeSkill.id}
                onClick={() => setSelectedId(skill.id)}
              >
                <div className='agent-skill-top'>
                  <code className='agent-skill-id'>{skill.id}</code>
                  {filter === 'all' && (
                    <span
                      className={
                        skill.tier === 'core'
                          ? 'agent-tier-tag core'
                          : 'agent-tier-tag'
                      }
                    >
                      {skill.tier === 'core'
                        ? page.catalogTierChips.core
                        : page.catalogTierChips.library}
                    </span>
                  )}
                </div>
                <span className='agent-skill-sum'>{summary}</span>
              </button>
            )
          })}
        </div>

        <aside className='agent-skill-detail' aria-live='polite'>
          <div
            className={
              activeSkill.tier === 'core'
                ? 'agent-tier-tag core'
                : 'agent-tier-tag'
            }
          >
            {activeSkill.tier === 'core'
              ? page.catalogDetailLabels.tierCore
              : page.catalogDetailLabels.tierLibrary}
          </div>
          <h3>{activeSkill.id}</h3>
          <p className='agent-panel-lead'>
            {page.skillSummaries[activeSkill.id]}
          </p>

          <div className='agent-detail-block'>
            <strong>{page.catalogDetailLabels.install}</strong>
            <div className='agent-code agent-code-multi'>
              <pre>{installCommand}</pre>
              <button
                className='agent-copy'
                type='button'
                aria-label={
                  copiedText === installCommand ? page.copied : page.copy
                }
                onClick={() => void copyToClipboard(installCommand)}
              >
                <Icon name={copiedText === installCommand ? 'check' : 'copy'} />
              </button>
            </div>
          </div>

          <div className='agent-detail-block'>
            <strong>{page.catalogDetailLabels.cli}</strong>
            <div className='agent-code agent-code-multi'>
              <pre>{activeSkill.cliCommand}</pre>
            </div>
          </div>
        </aside>
      </div>
    </div>
  )
}
