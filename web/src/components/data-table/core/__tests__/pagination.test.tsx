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
import {
  getCoreRowModel,
  getPaginationRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it } from 'vitest'

import { DataTablePagination } from '../pagination'

const rows = [{ id: 1 }, { id: 2 }, { id: 3 }]
const emptyRows: { id: number }[] = []

function Fixture(props: { empty?: boolean; compact?: boolean }) {
  const table = useReactTable({
    data: props.empty ? emptyRows : rows,
    columns: [{ accessorKey: 'id' }],
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    initialState: { pagination: { pageIndex: 0, pageSize: 2 } },
  })
  return <DataTablePagination table={table} compact={props.compact} />
}
it('moves between pages in compact mode and disables the boundary actions', async () => {
  const user = userEvent.setup()
  render(<Fixture compact />)
  expect(screen.getByText('1 / 2')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Go to previous page' })
  ).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(screen.getByText('2 / 2')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Go to previous page' }))
  expect(screen.getByText('1 / 2')).toBeVisible()
})
it('shows a valid empty page with navigation disabled', () => {
  render(<Fixture empty compact />)
  expect(screen.getByText('1 / 1')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Go to previous page' })
  ).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
})
it('changes the number of pages using the named page size selector', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  const selector = screen.getByRole('combobox', { name: 'Rows per page' })

  selector.focus()
  await user.keyboard('{Enter}')
  const tenRows = await screen.findByRole('option', { name: '10' })
  await user.click(tenRows)

  expect(selector).toHaveTextContent('10')
  expect(screen.queryByRole('button', { name: 'Go to page 2' })).toBeNull()
})
it('announces the current page and supports keyboard navigation in the default layout', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  const first = screen.getByRole('button', { name: 'Go to first page' })
  const previous = screen.getByRole('button', { name: 'Go to previous page' })
  const next = screen.getByRole('button', { name: 'Go to next page' })
  const last = screen.getByRole('button', { name: 'Go to last page' })
  const pageOne = screen.getByRole('button', { name: 'Go to page 1' })
  const pageTwo = screen.getByRole('button', { name: 'Go to page 2' })

  expect(first).toBeDisabled()
  expect(previous).toBeDisabled()
  expect(pageOne).toHaveAttribute('aria-current', 'page')

  next.focus()
  await user.keyboard('{Enter}')
  expect(pageTwo).toHaveAttribute('aria-current', 'page')
  expect(pageOne).not.toHaveAttribute('aria-current')
  expect(next).toBeDisabled()
  expect(last).toBeDisabled()

  await user.click(pageOne)
  expect(pageOne).toHaveAttribute('aria-current', 'page')
})
