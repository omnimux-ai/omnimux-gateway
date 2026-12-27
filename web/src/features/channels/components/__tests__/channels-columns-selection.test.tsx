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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test } from 'vitest'

import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider } from '../channels-provider'

const channels = [1, 2].map((id) =>
  channelSchema.parse({
    id,
    type: 1,
    key: '',
    name: `Channel ${id}`,
    status: 1,
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
  })
)

function ChannelSelection({ data }: { data: Channel[] }) {
  const table = useReactTable({
    data,
    columns: useChannelsColumns({ enableSelection: true }),
    getCoreRowModel: getCoreRowModel(),
  })
  const header = table.getFlatHeaders().find((item) => item.id === 'select')

  return (
    <>
      {header &&
        flexRender(header.column.columnDef.header, header.getContext())}
      {table.getRowModel().rows.map((row) => {
        const cell = row
          .getAllCells()
          .find((item) => item.column.id === 'select')
        return (
          <div key={row.id}>
            {cell && flexRender(cell.column.columnDef.cell, cell.getContext())}
          </div>
        )
      })}
    </>
  )
}

test('uses one control per selection and supports the mixed and all-selected states by keyboard', async () => {
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <ChannelSelection data={channels} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const selectAll = screen.getByRole('checkbox', { name: 'Select all' })
  const [firstRow, secondRow] = screen.getAllByRole('checkbox', {
    name: 'Select row',
  })
  expect(screen.getAllByRole('checkbox', { hidden: true })).toEqual([
    selectAll,
    firstRow,
    secondRow,
  ])

  await user.tab()
  await user.tab()
  expect(firstRow).toHaveFocus()
  await user.keyboard(' ')
  expect(firstRow).toBeChecked()
  expect(secondRow).not.toBeChecked()
  expect(selectAll).toBePartiallyChecked()

  await user.tab({ shift: true })
  expect(selectAll).toHaveFocus()
  await user.keyboard(' ')
  expect(selectAll).toBeChecked()
  expect(secondRow).toBeChecked()

  await user.keyboard(' ')
  expect(selectAll).not.toBeChecked()
  expect(firstRow).not.toBeChecked()
  expect(secondRow).not.toBeChecked()
})
