import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { DataTable } from './DataTable'
import type { Column } from './DataTable'

interface Row {
  name: string
  calls: number
}

const rows: Row[] = [
  { name: 'auth', calls: 120 },
  { name: 'checkout', calls: 4000 },
  { name: 'payment', calls: 900 },
]

const columns: Column<Row>[] = [
  { key: 'name', header: 'Service', render: (row) => row.name, compare: (a, b) => a.name.localeCompare(b.name) },
  {
    key: 'calls',
    header: 'Calls',
    numeric: true,
    align: 'right',
    render: (row) => String(row.calls),
    compare: (a, b) => a.calls - b.calls,
  },
]

function names(): string[] {
  return screen
    .getAllByRole('row')
    .slice(1)
    .map((row) => row.querySelector('td')!.textContent!.trim())
}

describe('DataTable', () => {
  it('renders the rows in the order it was given', () => {
    render(<DataTable columns={columns} rows={rows} rowKey={(row) => row.name} />)

    expect(names()).toEqual(['auth', 'checkout', 'payment'])
  })

  it('applies the initial sort', () => {
    render(
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.name}
        initialSort={{ key: 'calls', direction: 'desc' }}
      />,
    )

    expect(names()).toEqual(['checkout', 'payment', 'auth'])
  })

  it('sorts a numeric column largest first on the first click', async () => {
    const user = userEvent.setup()
    render(<DataTable columns={columns} rows={rows} rowKey={(row) => row.name} />)

    await user.click(screen.getByRole('button', { name: /calls/i }))

    expect(names()).toEqual(['checkout', 'payment', 'auth'])
  })

  it('reverses the sort on a second click of the same column', async () => {
    const user = userEvent.setup()
    render(<DataTable columns={columns} rows={rows} rowKey={(row) => row.name} />)

    const header = screen.getByRole('button', { name: /calls/i })
    await user.click(header)
    await user.click(header)

    expect(names()).toEqual(['auth', 'payment', 'checkout'])
  })

  it('reports the sorted column to assistive technology', async () => {
    const user = userEvent.setup()
    render(<DataTable columns={columns} rows={rows} rowKey={(row) => row.name} />)

    await user.click(screen.getByRole('button', { name: /service/i }))

    expect(screen.getByRole('columnheader', { name: /service/i })).toHaveAttribute(
      'aria-sort',
      'ascending',
    )
  })

  it('says so when there is nothing to show', () => {
    render(
      <DataTable columns={columns} rows={[]} rowKey={(row) => row.name} empty="No services yet" />,
    )

    expect(screen.getByText('No services yet')).toBeInTheDocument()
  })

  it('reports a row click, including from the keyboard', async () => {
    const user = userEvent.setup()
    const onRowClick = vi.fn()
    render(
      <DataTable columns={columns} rows={rows} rowKey={(row) => row.name} onRowClick={onRowClick} />,
    )

    await user.click(screen.getByText('checkout'))
    expect(onRowClick).toHaveBeenCalledWith(rows[1])

    await user.tab()
    await user.keyboard('{Enter}')
    expect(onRowClick).toHaveBeenCalledTimes(2)
  })
})
