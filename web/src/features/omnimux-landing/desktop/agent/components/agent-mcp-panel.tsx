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
import { useMemo, useState } from 'react'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { Icon } from '../../components/cn/icons'
import {
  AGENT_MCP_TOOLS,
  AGENT_MCP_TOOLSET_IDS,
  AGENT_STDIO_TOOLS,
  AGENT_STDIO_TOOLSET_IDS,
  type AgentMcpToolsetId,
  type AgentPageContent,
  type AgentStdioToolsetId,
} from '../content'

type McpTransportMode = 'remote' | 'stdio'

export function AgentMcpPanel(props: { page: AgentPageContent }) {
  const page = props.page
  const section = page.mcpSection
  const [mode, setMode] = useState<McpTransportMode>('remote')
  const [remoteToolset, setRemoteToolset] = useState<AgentMcpToolsetId | 'all'>(
    'all'
  )
  const [stdioToolset, setStdioToolset] = useState<AgentStdioToolsetId | 'all'>(
    'all'
  )
  const [stdioFullSurface, setStdioFullSurface] = useState(false)
  const [readOnlyOnly, setReadOnlyOnly] = useState(false)
  const { copyToClipboard, copiedText } = useCopyToClipboard({ notify: false })

  const visibleRemoteTools = useMemo(() => {
    return AGENT_MCP_TOOLS.filter((tool) => {
      if (remoteToolset !== 'all' && tool.toolset !== remoteToolset) {
        return false
      }
      if (readOnlyOnly && !tool.readOnly) {
        return false
      }
      return true
    })
  }, [remoteToolset, readOnlyOnly])

  const visibleStdioTools = useMemo(() => {
    return AGENT_STDIO_TOOLS.filter((tool) => {
      if (stdioToolset === 'all') {
        if (tool.optIn) return false
      } else if (tool.toolset !== stdioToolset) {
        return false
      }
      if (readOnlyOnly && !tool.readOnly) {
        return false
      }
      return true
    })
  }, [stdioToolset, readOnlyOnly])

  const remoteEndpoint = useMemo(() => {
    if (remoteToolset === 'all') {
      return 'https://omnimux.ai/api/mcp'
    }
    return `https://omnimux.ai/api/mcp?toolsets=${remoteToolset}`
  }, [remoteToolset])

  const stdioFlags = useMemo(() => {
    const flags: string[] = []
    if (stdioFullSurface) {
      flags.push('--surface', 'full')
    }
    if (stdioToolset !== 'all') {
      flags.push('--toolsets', stdioToolset)
    }
    if (readOnlyOnly) {
      flags.push('--read-only')
    }
    return flags
  }, [stdioFullSurface, stdioToolset, readOnlyOnly])

  const configSnippet = useMemo(() => {
    if (mode === 'remote') {
      return JSON.stringify(
        {
          mcpServers: {
            omnimux: {
              type: 'http',
              url: remoteEndpoint,
            },
          },
        },
        null,
        2
      )
    }

    const args = ['-y', '@omnimux/cli', 'mcp', 'serve', ...stdioFlags]
    return JSON.stringify(
      {
        mcpServers: {
          omnimux: {
            command: 'npx',
            args,
          },
        },
      },
      null,
      2
    )
  }, [mode, remoteEndpoint, stdioFlags])

  const stdioInspectCommand = useMemo(() => {
    if (stdioFlags.length === 0) {
      return 'omnimux mcp tools'
    }
    return `omnimux mcp tools ${stdioFlags.join(' ')}`
  }, [stdioFlags])

  const activeStdioToolsetSummary =
    stdioToolset !== 'all' ? section.stdioToolsets[stdioToolset].summary : null

  return (
    <div className='agent-panel-box agent-mcp-box'>
      <div className='agent-mcp-top'>
        <div className='agent-tabs' role='tablist' aria-label={section.title}>
          <button
            type='button'
            role='tab'
            aria-selected={mode === 'remote'}
            onClick={() => setMode('remote')}
          >
            {section.remoteTab}
          </button>
          <button
            type='button'
            role='tab'
            aria-selected={mode === 'stdio'}
            onClick={() => setMode('stdio')}
          >
            {section.stdioTab}
          </button>
        </div>

        <div className='agent-mcp-toggles'>
          {mode === 'stdio' && (
            <button
              type='button'
              aria-pressed={stdioFullSurface}
              className='agent-mcp-toggle'
              onClick={() => setStdioFullSurface((prev) => !prev)}
            >
              {section.stdioSurfaceFullToggle}
            </button>
          )}
          <button
            type='button'
            aria-pressed={readOnlyOnly}
            className='agent-mcp-toggle'
            onClick={() => setReadOnlyOnly((prev) => !prev)}
          >
            {section.readOnlyFilter}
          </button>
        </div>
      </div>

      {mode === 'remote' ? (
        <div
          className='agent-mcp-pills'
          role='group'
          aria-label={section.allToolsets}
        >
          <button
            type='button'
            className='agent-mcp-pill'
            aria-pressed={remoteToolset === 'all'}
            onClick={() => setRemoteToolset('all')}
          >
            {section.allToolsets}
          </button>
          {AGENT_MCP_TOOLSET_IDS.map((id) => (
            <button
              key={id}
              type='button'
              className='agent-mcp-pill'
              aria-pressed={remoteToolset === id}
              onClick={() => setRemoteToolset(id)}
            >
              {section.toolsets[id].label}
            </button>
          ))}
        </div>
      ) : (
        <div
          className='agent-mcp-pills'
          role='group'
          aria-label={section.stdioAllToolsets}
        >
          <button
            type='button'
            className='agent-mcp-pill'
            aria-pressed={stdioToolset === 'all'}
            onClick={() => setStdioToolset('all')}
          >
            {section.stdioAllToolsets}
          </button>
          {AGENT_STDIO_TOOLSET_IDS.map((id) => (
            <button
              key={id}
              type='button'
              className='agent-mcp-pill'
              aria-pressed={stdioToolset === id}
              onClick={() => setStdioToolset(id)}
            >
              {section.stdioToolsets[id].label}
            </button>
          ))}
        </div>
      )}

      <div className='agent-mcp-snippets'>
        {mode === 'remote' && (
          <div className='agent-mcp-snippet-block'>
            <span className='agent-meta-label'>{section.endpointLabel}</span>
            <div className='agent-code agent-code-multi'>
              <pre>{remoteEndpoint}</pre>
              <button
                className='agent-copy'
                type='button'
                aria-label={
                  copiedText === remoteEndpoint ? page.copied : page.copy
                }
                onClick={() => void copyToClipboard(remoteEndpoint)}
              >
                <Icon name={copiedText === remoteEndpoint ? 'check' : 'copy'} />
              </button>
            </div>
          </div>
        )}

        <div className='agent-mcp-snippet-block'>
          <span className='agent-meta-label'>{section.configLabel}</span>
          <div className='agent-code agent-code-multi'>
            <pre>{configSnippet}</pre>
            <button
              className='agent-copy'
              type='button'
              aria-label={
                copiedText === configSnippet ? page.copied : page.copy
              }
              onClick={() => void copyToClipboard(configSnippet)}
            >
              <Icon name={copiedText === configSnippet ? 'check' : 'copy'} />
            </button>
          </div>
          {mode === 'stdio' && (
            <p className='agent-panel-note'>{section.stdioToolsetNote}</p>
          )}
          {mode === 'remote' && readOnlyOnly && (
            <p className='agent-panel-note'>{section.remoteReadOnlyNote}</p>
          )}
        </div>
      </div>

      {mode === 'remote' ? (
        <>
          <div className='agent-mcp-meta-row'>
            <p className='agent-panel-note'>{section.oauthHint}</p>
            <Link className='agent-mcp-sec-link' to='/security'>
              {section.securityLinkLabel}
            </Link>
          </div>

          <div className='agent-mcp-tools-head'>
            <strong>
              {section.toolCountLabel.replace(
                '{count}',
                String(visibleRemoteTools.length)
              )}
            </strong>
            {remoteToolset !== 'all' && (
              <span>{section.toolsets[remoteToolset].summary}</span>
            )}
          </div>

          <div className='agent-mcp-tools-grid'>
            {visibleRemoteTools.map((tool) => (
              <article className='agent-mcp-tool-card' key={tool.name}>
                <div className='agent-mcp-tool-head'>
                  <code>{tool.name}</code>
                  <span
                    className={
                      tool.readOnly ? 'agent-stat ok' : 'agent-stat warn'
                    }
                  >
                    {tool.readOnly ? section.readOnlyBadge : section.writeBadge}
                  </span>
                </div>
                <p>{section.tools[tool.name]}</p>
                <span className='agent-mcp-scope'>
                  {tool.scope || section.anyGrantScope}
                </span>
              </article>
            ))}
          </div>
        </>
      ) : (
        <>
          <div className='agent-mcp-meta-row'>
            <p className='agent-panel-note'>{section.stdioAuthHint}</p>
            <Link className='agent-mcp-sec-link' to='/keys'>
              {section.keysLinkLabel}
            </Link>
          </div>

          <div className='agent-mcp-snippet-block'>
            <span className='agent-meta-label'>
              {section.stdioInspectLabel}
            </span>
            <div className='agent-code agent-code-multi'>
              <pre>{stdioInspectCommand}</pre>
              <button
                className='agent-copy'
                type='button'
                aria-label={
                  copiedText === stdioInspectCommand ? page.copied : page.copy
                }
                onClick={() => void copyToClipboard(stdioInspectCommand)}
              >
                <Icon
                  name={copiedText === stdioInspectCommand ? 'check' : 'copy'}
                />
              </button>
            </div>
          </div>

          {stdioFullSurface ? (
            <p className='agent-panel-note'>{section.stdioFullSurfaceNote}</p>
          ) : (
            <>
              <div className='agent-mcp-tools-head'>
                <strong>
                  {section.toolCountLabel.replace(
                    '{count}',
                    String(visibleStdioTools.length)
                  )}
                </strong>
                {activeStdioToolsetSummary && (
                  <span>{activeStdioToolsetSummary}</span>
                )}
              </div>

              <div className='agent-mcp-tools-grid'>
                {visibleStdioTools.map((tool) => (
                  <article className='agent-mcp-tool-card' key={tool.name}>
                    <div className='agent-mcp-tool-head'>
                      <code>{tool.name}</code>
                      <span
                        className={
                          tool.readOnly ? 'agent-stat ok' : 'agent-stat warn'
                        }
                      >
                        {tool.readOnly
                          ? section.readOnlyBadge
                          : section.writeBadge}
                      </span>
                    </div>
                    <p>{section.stdioTools[tool.name]}</p>
                  </article>
                ))}
              </div>
            </>
          )}
        </>
      )}
    </div>
  )
}
