import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router'
import { describe, expect, it } from 'vitest'

import { Sections } from './Sections'

function Search() {
  return <p data-testid="search">{useLocation().search}</p>
}

function mount(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Sections
        label="Application"
        sections={[
          { id: 'dashboard', label: 'Dashboard', content: <p>the map</p> },
          { id: 'transactions', label: 'Business transactions', count: 4, content: <p>the transactions</p> },
          { id: 'tiers', label: 'Tiers', content: <p>the tiers</p> },
        ]}
      />
      <Search />
    </MemoryRouter>,
  )
}

describe('Sections', () => {
  it('opens the first section with no parameter and moves through ?tab=, keeping the rest', async () => {
    mount('/applications/shop?range=1h')
    expect(screen.getByText('the map')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Dashboard' })).toHaveAttribute('aria-selected', 'true')

    await userEvent.click(screen.getByRole('tab', { name: /Business transactions/ }))
    expect(screen.getByText('the transactions')).toBeInTheDocument()
    // Only the open section is mounted.
    expect(screen.queryByText('the map')).not.toBeInTheDocument()
    expect(screen.getByTestId('search').textContent).toBe('?range=1h&tab=transactions')

    await userEvent.click(screen.getByRole('tab', { name: 'Dashboard' }))
    expect(screen.getByTestId('search').textContent).toBe('?range=1h')
  })

  it('reads an unknown section as the first, and walks the row with the arrow keys', async () => {
    mount('/applications/shop?tab=gone')
    expect(screen.getByRole('tabpanel')).toHaveTextContent('the map')

    screen.getByRole('tab', { name: 'Dashboard' }).focus()
    await userEvent.keyboard('{ArrowLeft}')
    expect(screen.getByRole('tab', { name: 'Tiers' })).toHaveFocus()
    expect(screen.getByRole('tabpanel')).toHaveTextContent('the tiers')
    await userEvent.keyboard('{ArrowRight}')
    expect(screen.getByRole('tabpanel')).toHaveTextContent('the map')
  })
})
