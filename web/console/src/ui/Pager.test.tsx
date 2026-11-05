import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router'
import { describe, expect, it } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import { NameSearch } from './NameSearch'
import { Pager, pageNumbers, usePage, withoutPages } from './Pager'

const names = Array.from({ length: 30 }, (_, i) => `app-${String(i + 1).padStart(2, '0')}`)

function Paged({ items, size = 12 }: { items: string[]; size?: number }) {
  const page = usePage(items.length, size)
  const { search } = useLocation()
  return (
    <>
      <ul>
        {items.slice(page.start, page.end).map((name) => (
          <li key={name}>{name}</li>
        ))}
      </ul>
      <Pager page={page} />
      <p data-testid="search">{search}</p>
    </>
  )
}

function mount(path: string, items = names) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <NameSearch />
        <Paged items={items} />
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('Pager', () => {
  it('shows one page and moves through the URL, keeping the rest of the query', async () => {
    mount('/applications?range=1h')
    expect(screen.getAllByRole('listitem')).toHaveLength(12)
    expect(screen.getByText('app-01')).toBeInTheDocument()
    expect(screen.getByText('1–12 of 30')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Page 1' })).toHaveAttribute('aria-current', 'page')

    await userEvent.click(screen.getByRole('button', { name: 'Next page' }))
    expect(screen.getByText('app-13')).toBeInTheDocument()
    expect(screen.queryByText('app-01')).not.toBeInTheDocument()
    expect(screen.getByTestId('search').textContent).toBe('?range=1h&page=2')

    await userEvent.click(screen.getByRole('button', { name: 'Page 3' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(6)
    expect(screen.getByText('25–30 of 30')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled()

    await userEvent.click(screen.getByRole('button', { name: 'Page 1' }))
    // Page one is the page without a parameter, so its URL is the list's own.
    expect(screen.getByTestId('search').textContent).toBe('?range=1h')
  })

  it('clamps a page past the end to the last one', () => {
    mount('/applications?page=9')
    expect(screen.getByText('app-25')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Page 3' })).toHaveAttribute('aria-current', 'page')
  })

  it('draws nothing when everything fits on one page', () => {
    mount('/applications', names.slice(0, 5))
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
  })

  it('goes back to page one when the filter changes', async () => {
    mount('/applications?page=3')
    await userEvent.type(screen.getByRole('searchbox'), '1')
    expect(screen.getByTestId('search').textContent).toBe('?q=1')
  })
})

describe('pageNumbers', () => {
  it('lists every page when there are few', () => {
    expect(pageNumbers(1, 5)).toEqual([1, 2, 3, 4, 5])
  })

  it('keeps the ends and the neighbours, with gaps between', () => {
    expect(pageNumbers(1, 20)).toEqual([1, 2, null, 20])
    expect(pageNumbers(10, 20)).toEqual([1, null, 9, 10, 11, null, 20])
    expect(pageNumbers(20, 20)).toEqual([1, null, 19, 20])
    // A gap of one page is the page itself, not an ellipsis standing for it.
    expect(pageNumbers(4, 20)).toEqual([1, 2, 3, 4, 5, null, 20])
  })
})

describe('withoutPages', () => {
  it('drops every page parameter and nothing else', () => {
    expect(withoutPages('?range=1h&page=3&page-unfiled=2&q=x')).toBe('?range=1h&q=x')
    expect(withoutPages('?page=2')).toBe('')
    expect(withoutPages('')).toBe('')
  })
})
