import { act, fireEvent, render, screen } from '@testing-library/react'
import { useRef } from 'react'
import { describe, expect, it } from 'vitest'
import { Link, MemoryRouter, Route, Routes, useNavigate } from 'react-router'

import { useRouteFocus } from './useRouteFocus'

function Shell() {
  const main = useRef<HTMLElement>(null)
  useRouteFocus(main)
  const navigate = useNavigate()
  return (
    <>
      <Link to="/b">to b</Link>
      <Link to="/a?tab=x">same page</Link>
      <button type="button" onClick={() => navigate(-1)}>
        back
      </button>
      <main tabIndex={-1} ref={main} data-testid="main">
        <Routes>
          <Route path="/a" element={<p>page a</p>} />
          <Route path="/b" element={<p>page b</p>} />
        </Routes>
      </main>
    </>
  )
}

function scrollMain(to: number) {
  const main = screen.getByTestId('main')
  main.scrollTop = to
  fireEvent.scroll(main)
}

describe('useRouteFocus', () => {
  it('leaves focus alone on the first page', () => {
    render(
      <MemoryRouter initialEntries={['/a']}>
        <Shell />
      </MemoryRouter>,
    )
    expect(document.activeElement).toBe(document.body)
  })

  it('opens a new path at the top with focus on main, and Back returns to where it was', () => {
    render(
      <MemoryRouter initialEntries={['/a']}>
        <Shell />
      </MemoryRouter>,
    )
    scrollMain(400)

    act(() => screen.getByText('to b').click())
    expect(screen.getByText('page b')).toBeInTheDocument()
    expect(screen.getByTestId('main').scrollTop).toBe(0)
    expect(document.activeElement).toBe(screen.getByTestId('main'))

    act(() => screen.getByText('back').click())
    expect(screen.getByText('page a')).toBeInTheDocument()
    expect(screen.getByTestId('main').scrollTop).toBe(400)
  })

  it('keeps the place when only the query string changes', () => {
    render(
      <MemoryRouter initialEntries={['/a']}>
        <Shell />
      </MemoryRouter>,
    )
    scrollMain(250)
    act(() => screen.getByText('same page').click())
    expect(screen.getByTestId('main').scrollTop).toBe(250)
  })
})
