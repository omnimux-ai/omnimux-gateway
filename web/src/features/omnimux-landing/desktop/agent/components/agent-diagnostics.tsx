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
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { Icon } from '../../components/cn/icons'
import {
  findAgentHost,
  type AgentHostId,
  type AgentPageContent,
} from '../content'

/** `omnimux doctor` check matrix and host-aware local stdio MCP setup box. */
export function AgentDiagnostics(props: {
  page: AgentPageContent
  hostId: AgentHostId
}) {
  const page = props.page
  const host = findAgentHost(props.hostId)
  const { copyToClipboard, copiedText } = useCopyToClipboard({ notify: false })

  return (
    <div className='agent-diag-grid'>
      <div className='agent-panel-box'>
        <h3>{page.doctorTitle}</h3>
        <table className='agent-diag-table'>
          <thead>
            <tr>
              <th>{page.doctorCols.check}</th>
              <th>{page.doctorCols.status}</th>
              <th>{page.doctorCols.detail}</th>
            </tr>
          </thead>
          <tbody>
            {page.doctorChecks.map((row) => (
              <tr key={row.id}>
                <td>
                  <code>{row.id}</code>
                </td>
                <td>
                  <span
                    className={
                      row.status === 'warn'
                        ? 'agent-stat warn'
                        : 'agent-stat ok'
                    }
                  >
                    {row.status}
                  </span>
                </td>
                <td>{row.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <div className='agent-panel-box'>
        <h3>{page.mcpTitle}</h3>
        <p className='agent-panel-lead'>{page.mcpLead}</p>
        <div className='agent-code agent-code-multi'>
          <pre>{host.setupCommand}</pre>
          <button
            className='agent-copy'
            type='button'
            aria-label={
              copiedText === host.setupCommand ? page.copied : page.copy
            }
            onClick={() => void copyToClipboard(host.setupCommand)}
          >
            <Icon name={copiedText === host.setupCommand ? 'check' : 'copy'} />
          </button>
        </div>
        <p className='agent-panel-note'>{page.mcpNote}</p>
      </div>
    </div>
  )
}
