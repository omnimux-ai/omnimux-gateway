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
import { render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, test, vi } from 'vitest'

import { ConfirmDialog } from '@/components/confirm-dialog'

import { NumericSpinnerInput } from '../numeric-spinner-input'

test('allows keyboard users to step, edit, and cancel a named numeric value', async () => {
  const onCommit = vi.fn()
  function ExampleSpinner() {
    const [value, setValue] = useState(5)
    return (
      <NumericSpinnerInput
        label='Priority'
        value={value}
        min={4}
        max={8}
        onChange={setValue}
        onCommit={onCommit}
      />
    )
  }
  const user = userEvent.setup()
  render(<ExampleSpinner />)
  const spinner = within(screen.getByRole('group', { name: 'Priority' }))
  const decrement = spinner.getByRole('button', { name: 'Priority, Decrement' })
  const increment = spinner.getByRole('button', { name: 'Priority, Increment' })

  await user.tab()
  expect(decrement).toHaveFocus()
  await user.keyboard('{Enter}')
  expect(decrement).toBeDisabled()
  expect(spinner.getByRole('button', { name: 'Priority 4' })).toBeVisible()

  await user.click(increment)
  expect(spinner.getByRole('button', { name: 'Priority 5' })).toBeVisible()
  await user.tab({ shift: true })
  expect(spinner.getByRole('button', { name: 'Priority 5' })).toHaveFocus()

  await user.keyboard('{Enter}')
  const input = spinner.getByRole('textbox', { name: 'Priority' })
  expect(input).toHaveFocus()
  await user.clear(input)
  await user.type(input, '99{Enter}')
  await waitFor(() =>
    expect(spinner.getByRole('button', { name: 'Priority 8' })).toHaveFocus()
  )
  expect(onCommit).toHaveBeenCalledTimes(1)
  expect(increment).toBeDisabled()

  await user.keyboard('{Enter}')
  const edit = spinner.getByRole('textbox', { name: 'Priority' })
  await user.clear(edit)
  await user.type(edit, '7{Escape}')
  await waitFor(() =>
    expect(spinner.getByRole('button', { name: 'Priority 8' })).toHaveFocus()
  )
})

test('returns to the edited tag value after canceling a batch update', async () => {
  function TagPriority() {
    const [open, setOpen] = useState(false)
    return (
      <>
        <NumericSpinnerInput
          label='Priority'
          value={5}
          onChange={() => setOpen(true)}
        />
        <ConfirmDialog
          open={open}
          onOpenChange={setOpen}
          title='Confirm Batch Update'
          desc='Update all channels?'
          handleConfirm={() => setOpen(false)}
        />
      </>
    )
  }
  const user = userEvent.setup()
  render(<TagPriority />)
  screen.getByRole('button', { name: 'Priority 5' }).focus()
  await user.keyboard('{Enter}')
  const input = screen.getByRole('textbox', { name: 'Priority' })
  await user.clear(input)
  await user.type(input, '9{Enter}')
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus()
  )
  await user.keyboard('{Enter}')
  await waitFor(() => {
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Priority 5' })).toHaveFocus()
  })
})
