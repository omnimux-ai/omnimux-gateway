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
import { Link } from '@tanstack/react-router'
import { useState } from 'react'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { AgentBrandIcon } from '../../components/cn/agent-brand-icon'
import { Icon } from '../../components/cn/icons'
import {
  AGENT_HOSTS,
  findAgentHost,
  formatHostTargetArg,
  type AgentHostId,
  type AgentKind,
  type AgentPageContent,
} from '../content'

/** Host-aware interactive onboarding card: agents.md prompt + 3-step setup rail. */
export function AgentInstall(props: {
  kind: AgentKind
  page: AgentPageContent
  hostId: AgentHostId
  onHostChange: (next: AgentHostId) => void
}) {
  const page = props.page
  const host = findAgentHost(props.hostId)
  const [step, setStep] = useState(0)
  const { copyToClipboard, copiedText } = useCopyToClipboard({ notify: false })

  const hostLabel = host.id === 'custom' ? page.hostCustomLabel : host.label
  const targetArg = formatHostTargetArg(host)
  const agentPrompt = page.agentPromptTemplate
    .replace('{host}', hostLabel)
    .replace('{targetArg}', targetArg)

  const currentStep = page.steps[step] ?? page.steps[0]
  let resolvedCommand = currentStep.command
  if (step === 0) {
    if (props.kind === 'skills') {
      resolvedCommand = host.skillsInstall
    } else if (props.kind === 'mcp') {
      resolvedCommand = host.mcpInstall
    } else {
      resolvedCommand = host.cliInstall
    }
  } else if (step === 2) {
    resolvedCommand =
      props.kind === 'mcp'
        ? host.mcpVerifyCommand
        : `omnimux doctor\n${host.setupCommand}`
  }

  return (
    <div className='agent-install'>
      <div className='agent-tabs' role='tablist' aria-label={page.hostAria}>
        {AGENT_HOSTS.map((item) => {
          const label = item.id === 'custom' ? page.hostCustomLabel : item.label
          return (
            <button
              key={item.id}
              type='button'
              role='tab'
              aria-selected={item.id === props.hostId}
              onClick={() => props.onHostChange(item.id)}
            >
              {item.id === 'custom' ? (
                <Icon name='term' />
              ) : (
                <AgentBrandIcon brand={item.id} size={16} />
              )}
              {label}
            </button>
          )
        })}
      </div>

      <div className='agent-prompt-banner'>
        <div className='agent-prompt-head'>
          <strong>{page.agentPromptTitle}</strong>
          <span>{page.agentPromptTag}</span>
        </div>
        <div className='agent-code agent-code-multi'>
          <pre>{agentPrompt}</pre>
          <button
            className='agent-copy'
            type='button'
            aria-label={copiedText === agentPrompt ? page.copied : page.copy}
            onClick={() => void copyToClipboard(agentPrompt)}
          >
            <Icon name={copiedText === agentPrompt ? 'check' : 'copy'} />
          </button>
        </div>
      </div>

      <div className='agent-host-meta'>
        {props.kind !== 'mcp' && (
          <div>
            <span className='agent-meta-label'>{page.hostPathLabel}</span>
            <code className='agent-meta-value'>{host.skillPath}</code>
          </div>
        )}
        <div>
          <span className='agent-meta-label'>{page.hostMcpLabel}</span>
          <span className='agent-meta-value'>
            {page.hostMcpNotes[host.mcpNoteKey]}
          </span>
        </div>
      </div>

      <div className='agent-steps'>
        <div className='agent-rail' role='tablist' aria-label={page.stepLabel}>
          {page.steps.map((item, index) => (
            <button
              key={item.title}
              type='button'
              role='tab'
              aria-current={index === step ? 'step' : undefined}
              aria-selected={index === step}
              onClick={() => setStep(index)}
            >
              <i aria-hidden='true'>{index + 1}</i>
              {item.title}
            </button>
          ))}
        </div>
        <div className='agent-stepbody'>
          <h2 className='agent-step-title'>
            {page.stepLabel}: {currentStep.title}
          </h2>
          {resolvedCommand && (
            <div className='agent-code agent-code-multi'>
              <pre>{resolvedCommand}</pre>
              <button
                className='agent-copy'
                type='button'
                aria-label={
                  copiedText === resolvedCommand ? page.copied : page.copy
                }
                onClick={() => void copyToClipboard(resolvedCommand ?? '')}
              >
                <Icon
                  name={copiedText === resolvedCommand ? 'check' : 'copy'}
                />
              </button>
            </div>
          )}
          {currentStep.action && (
            <Link
              className='btn btn-sm btn-primary'
              to={currentStep.action.href}
            >
              {currentStep.action.label}
            </Link>
          )}
          <p>{currentStep.body}</p>
          {step === 0 && props.kind !== 'mcp' && (
            <p className='agent-step-note'>{page.binaryNote}</p>
          )}
          {step === 1 && props.kind !== 'mcp' && (
            <p className='agent-step-note'>{page.tokenNote}</p>
          )}
        </div>
      </div>
    </div>
  )
}
