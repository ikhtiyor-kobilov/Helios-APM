import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { useSort } from './useSort'

const ROWS = [
  { name: 'beta', count: 2 },
  { name: 'alpha', count: 9 },
  { name: 'gamma', count: 5 },
]

function Table() {
  const { sorted, header } = useSort(ROWS, {
    name: { compare: (a, b) => a.name.localeCompare(b.name) },
    count: { compare: (a, b) => a.count - b.count, numeric: true },
  })
  return (
    <table>
      <thead>
        <tr>
          {header('name', 'Name')}
          {header('count', 'Count')}
        </tr>
      </thead>
      <tbody>
        {sorted.map((row) => (
          <tr key={row.name}>
            <td>{row.name}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

const order = () => screen.getAllByRole('cell').map((cell) => cell.textContent)

describe('useSort', () => {
  it('keeps the given order until a header is pressed, then sorts and says so', async () => {
    const user = userEvent.setup()
    render(<Table />)
    expect(order()).toEqual(['beta', 'alpha', 'gamma'])

    await user.click(screen.getByRole('button', { name: /Count/ }))
    expect(order()).toEqual(['alpha', 'gamma', 'beta'])
    expect(screen.getByRole('columnheader', { name: /Count/ })).toHaveAttribute('aria-sort', 'descending')

    await user.click(screen.getByRole('button', { name: /Name/ }))
    expect(order()).toEqual(['alpha', 'beta', 'gamma'])
    await user.click(screen.getByRole('button', { name: /Name/ }))
    expect(order()).toEqual(['gamma', 'beta', 'alpha'])
    expect(screen.getByRole('columnheader', { name: /Count/ })).toHaveAttribute('aria-sort', 'none')
  })
})
