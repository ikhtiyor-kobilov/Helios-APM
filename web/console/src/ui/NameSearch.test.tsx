import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Link, MemoryRouter, useLocation } from 'react-router'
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

  it('follows the URL when the URL moves and nobody is typing', async () => {
    function BackLink() {
      return <Link to="/services?q=orders">go</Link>
    }
    render(
      <MemoryRouter initialEntries={['/services?q=pay']}>
        <I18nProvider initial="en">
          <NameSearch />
          <BackLink />
        </I18nProvider>
      </MemoryRouter>,
    )
    const box = screen.getByRole('searchbox', { name: 'Filter by name' })
    expect(box).toHaveValue('pay')

    await userEvent.click(screen.getByRole('link', { name: 'go' }))

    expect(box).toHaveValue('orders')
  })

  it('goes to the filter on /, but not while something else is being typed in', async () => {
    render(
      <MemoryRouter>
        <I18nProvider initial="en">
          <NameSearch />
          <textarea aria-label="notes" />
        </I18nProvider>
      </MemoryRouter>,
    )
    const box = screen.getByRole('searchbox', { name: 'Filter by name' })

    await userEvent.click(screen.getByRole('textbox', { name: 'notes' }))
    await userEvent.keyboard('/')
    expect(box).not.toHaveFocus()

    await userEvent.click(document.body)
    await userEvent.keyboard('/')
    expect(box).toHaveFocus()
    // The slash opened the filter; it is not part of the filter.
    expect(box).toHaveValue('')
  })

  it('matches any of the names it is given', () => {
    expect(matchesName('pg', 'orders-db', 'pg-main')).toBe(true)
    expect(matchesName('  ', 'anything')).toBe(true)
    expect(matchesName('x', 'a', 'b')).toBe(false)
    // A field the API left out is no match, not a crash.
    expect(matchesName('x', undefined, null, 'xy')).toBe(true)
    expect(matchesName('x', undefined)).toBe(false)
  })
})
