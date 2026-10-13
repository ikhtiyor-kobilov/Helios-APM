import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router'
import { describe, expect, it } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import { NameSearch, matchesName, useNameQuery } from './NameSearch'

function Listed({ names }: { names: string[] }) {
  const [query] = useNameQuery()
  const { search } = useLocation()
  return (
    <>
      <ul>
        {names.filter((name) => matchesName(query, name)).map((name) => (
          <li key={name}>{name}</li>
        ))}
      </ul>
      <p data-testid="search">{search}</p>
    </>
  )
}

describe('NameSearch', () => {
  it('filters a list through the URL, so the filter follows the reader to the next page', async () => {
    render(
      <MemoryRouter initialEntries={['/services?range=1h']}>
        <I18nProvider initial="en">
          <NameSearch />
          <Listed names={['payments-api', 'orders', 'Payments-worker']} />
        </I18nProvider>
      </MemoryRouter>,
    )
    await userEvent.type(screen.getByRole('searchbox', { name: 'Filter by name' }), 'pay')
    expect(screen.getAllByRole('listitem').map((li) => li.textContent)).toEqual(['payments-api', 'Payments-worker'])
    expect(screen.getByTestId('search').textContent).toBe('?range=1h&q=pay')
  })

  it('matches any of the names it is given', () => {
    expect(matchesName('pg', 'orders-db', 'pg-main')).toBe(true)
    expect(matchesName('  ', 'anything')).toBe(true)
    expect(matchesName('x', 'a', 'b')).toBe(false)
  })
})
