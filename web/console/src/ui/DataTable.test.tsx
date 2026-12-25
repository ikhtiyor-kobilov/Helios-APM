import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'
import { describe, expect, it, vi } from 'vitest'

const downloads = vi.hoisted(() => [] as { name: string; text: string }[])
vi.mock('../lib/csv', async (original) => ({
  ...(await original<typeof import('../lib/csv')>()),
  downloadCsv: (name: string, text: string) => downloads.push({ name, text }),
}))

import { DataTable } from './DataTable'
import { I18nProvider } from '../i18n/I18nProvider'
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

  /*
   * A row that navigates is a link, not a `<tr onClick>`.
   *
   * The service list and the trace list are the two ways into everything else
   * here, and they were both click handlers on a focusable `<tr>`: no
   * ctrl-click, no middle-click, no "open in new tab", nothing to copy the
   * address of, and a focus stop that announced itself as a plain table row.
   * Opening four traces side by side is what comparing them means.
   */
  it('makes a navigating row a real link', async () => {
    render(
      <MemoryRouter>
        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(row) => row.name}
          rowHref={(row) => `/services/${row.name}`}
          linkLabel={(row) => row.name}
        />
      </MemoryRouter>,
    )

    const link = screen.getByRole('link', { name: 'checkout' })
    expect(link).toHaveAttribute('href', '/services/checkout')
  })

  it('lets a modified click belong to the browser, not to the row', async () => {
    const user = userEvent.setup()
    function linked() {
      return (
        <MemoryRouter initialEntries={['/']}>
          <Routes>
            <Route
              path="/"
              element={
                <DataTable
                  columns={columns}
                  rows={rows}
                  rowKey={(row) => row.name}
                  rowHref={(row) => `/services/${row.name}`}
                  linkLabel={(row) => row.name}
                />
              }
            />
            <Route path="/services/:name" element={<p>the service page</p>} />
          </Routes>
        </MemoryRouter>
      )
    }

    // A plain click anywhere in the row navigates: the whole row is the
    // target, which is what makes a dense table usable with a mouse.
    const { unmount } = render(linked())
    await user.click(screen.getByText('4000'))
    expect(screen.getByText('the service page')).toBeInTheDocument()
    unmount()

    // A ctrl-click belongs to the anchor and to the browser. Acting on it here
    // as well would open the row in a new tab and move this one at the same
    // time, which is the whole reason a row click had to stop being the only
    // way in.
    render(linked())
    await user.keyboard('{Control>}')
    await user.click(screen.getByText('4000'))
    await user.keyboard('{/Control}')
    expect(screen.queryByText('the service page')).not.toBeInTheDocument()
  })

  it('still reports a row click when the row is not a link', async () => {
    const user = userEvent.setup()
    const onRowClick = vi.fn()
    render(
      <DataTable columns={columns} rows={rows} rowKey={(row) => row.name} onRowClick={onRowClick} />,
    )

    await user.click(screen.getByText('checkout'))
    expect(onRowClick).toHaveBeenCalledWith(rows[1])
  })

  it('renders a page of a long list, sorted as a whole, with the rest a click away', async () => {
    const many: Row[] = Array.from({ length: 250 }, (_, i) => ({ name: `svc-${i}`, calls: i }))
    render(
      <I18nProvider initial="en">
        <DataTable
          columns={columns}
          rows={many}
          rowKey={(row) => row.name}
          initialSort={{ key: 'calls', direction: 'desc' }}
        />
      </I18nProvider>,
    )
    // The busiest of all 250 is first, not the busiest of the first page.
    expect(names()).toHaveLength(100)
    expect(names()[0]).toBe('svc-249')
    expect(screen.getByText('Showing 100 of 250')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Show 100 more' }))
    expect(names()).toHaveLength(200)
    await userEvent.click(screen.getByRole('button', { name: 'Show all 250' }))
    expect(names()).toHaveLength(250)
    expect(screen.queryByText(/Showing/)).toBeNull()
  })
})

/*
 * Fitting a table to its box. jsdom has no layout, so the widths a browser
 * would measure are given here: each heading's width by its column key, and
 * the box's own width, which a stubbed ResizeObserver lets the test change.
 */
describe('DataTable fitting its box', () => {
  const natural: Record<string, number> = { name: 600, calls: 200, rate: 200, seen: 200 }
  let box = 700
  let resized: (() => void) | undefined

  function stubLayout() {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      return { width: natural[this.dataset.key ?? ''] ?? 0 } as DOMRect
    })
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('table-scroll') ? box : 0
    })
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: () => void) {
          resized = callback
        }
        observe() {}
        disconnect() {}
      },
    )
  }

  interface Wide {
    name: string
  }
  const wide: Column<Wide>[] = [
    { key: 'name', header: 'Service', grow: true, render: (row) => row.name },
    { key: 'calls', header: 'Calls', render: () => '1' },
    { key: 'rate', header: 'Rate', drop: 1, render: () => '2' },
    { key: 'seen', header: 'Seen', drop: 2, render: () => '3' },
  ]

  function headers(): string[] {
    return screen.getAllByRole('columnheader').map((th) => th.textContent!.trim())
  }

  it('gives up the highest drop first, says so, and takes it back when the box grows', async () => {
    box = 700
    stubLayout()
    render(<DataTable columns={wide} rows={[{ name: 'auth' }]} rowKey={(row) => row.name} />)

    // 240 (a growing column's least) + 200 + 200 + 200 = 840 > 700: Seen goes,
    // and 640 fits, so Rate stays.
    expect(headers()).toEqual(['Service', 'Calls', 'Rate'])
    expect(screen.getByText(/Hidden to fit this window: Seen/)).toBeInTheDocument()

    box = 1000
    act(() => resized?.())
    expect(headers()).toEqual(['Service', 'Calls', 'Rate', 'Seen'])
    expect(screen.queryByText(/Hidden to fit/)).toBeNull()

    vi.unstubAllGlobals()
  })

  it('never hides a column without a drop, however narrow the box', () => {
    box = 100
    stubLayout()
    render(<DataTable columns={wide} rows={[{ name: 'auth' }]} rowKey={(row) => row.name} />)

    expect(headers()).toEqual(['Service', 'Calls'])
    vi.unstubAllGlobals()
  })

  it('measures nothing and hides nothing where there is no layout', () => {
    render(<DataTable columns={wide} rows={[{ name: 'auth' }]} rowKey={(row) => row.name} />)
    expect(headers()).toEqual(['Service', 'Calls', 'Rate', 'Seen'])
  })

  it('exports every row, sorted, including those past "show more"', async () => {
    downloads.length = 0
    const withRaw: Column<Row>[] = [columns[0]!, { ...columns[1]!, render: (row) => `${row.calls / 1000}k`, csv: (row) => row.calls }]
    render(
      <I18nProvider initial="en">
        <DataTable columns={withRaw} rows={rows} rowKey={(row) => row.name} caption="Busy services" pageSize={1} initialSort={{ key: 'calls', direction: 'desc' }} />
      </I18nProvider>,
    )
    await userEvent.click(screen.getByRole('button', { name: 'Export CSV (3)' }))
    expect(downloads).toEqual([{ name: 'sirius-busy-services', text: 'Service,Calls\r\ncheckout,4000\r\npayment,900\r\nauth,120\r\n' }])
    expect(document.querySelector('table[hidden]')).toBeNull()
  })
})
