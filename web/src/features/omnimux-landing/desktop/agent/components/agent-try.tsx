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
import type { AgentPageContent } from '../content'

/** Interactive scenario switcher beside a real CLI execution transcript. */
export function AgentTry(props: { page: AgentPageContent }) {
  const page = props.page
  const [selected, setSelected] = useState(0)
  const { copyToClipboard, copiedText } = useCopyToClipboard({ notify: false })

  const activeCase = page.tryCases[selected] ?? page.tryCases[0]

  return (
    <div className='agent-try'>
      <div>
        <h3 className='agent-try-title'>{page.tryHeading}</h3>
        <p>{page.tryBody}</p>
        <div
          className='agent-try-list'
          role='tablist'
          aria-label={page.tryTitle}
        >
          {page.tryCases.map((item, index) => (
            <button
              key={item.label}
              type='button'
              role='tab'
              className='agent-try-btn'
              aria-selected={index === selected}
              onClick={() => setSelected(index)}
            >
              {item.label}
            </button>
          ))}
        </div>
        {activeCase && (
          <div className='agent-tryrow'>
            <b>{activeCase.label}</b>
            <div className='agent-code'>
              <code>{activeCase.prompt}</code>
              <button
                className='agent-copy'
                type='button'
                aria-label={
                  copiedText === activeCase.prompt ? page.copied : page.copy
                }
                onClick={() => void copyToClipboard(activeCase.prompt)}
              >
                <Icon
                  name={copiedText === activeCase.prompt ? 'check' : 'copy'}
                />
              </button>
            </div>
          </div>
        )}
      </div>

      {activeCase && (
        <div className='agent-chat' aria-live='polite'>
          <div className='agent-chat-bar' aria-hidden='true'>
            <i />
            <i />
            <i />
          </div>
          <div className='agent-chat-body'>
            <div className='agent-msg user'>{activeCase.prompt}</div>
            <pre className='agent-msg bot agent-trace'>{activeCase.trace}</pre>
          </div>
        </div>
      )}
    </div>
  )
}
