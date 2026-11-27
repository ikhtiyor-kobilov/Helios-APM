import { fireEvent, render, screen } from '@testing-library/react'
import { Link, MemoryRouter, useLocation } from 'react-router'
import { describe, expect, it } from 'vitest'

import { OpensWindows, WindowsProvider, opensInWindow, pageTime, toParts, windowLocation } from './WindowStack'

function Address() {
  const { pathname, search } = useLocation()
  return <output data-testid="address">{pathname + search}</output>
}

describe('windows', () => {
  // A trace from three hours ago opens its error card from just before the
  // failure. The card is a window, and a window reads the time range from the
  // page: a range the link asked for that was dropped there left the card
  // reading the last fifteen minutes and saying the failure was not in them.
  it('keeps the time range a link opens a window with', () => {
    const asked = '?range=absolute&from=2026-11-27T13%3A39%3A41.000Z&to=2026-11-27T16%3A49%3A00.000Z&service=web'
    render(
      <MemoryRouter initialEntries={['/traces/ab?range=15m&env=prod']}>
        <WindowsProvider>
          <OpensWindows>
            <Link to={{ pathname: '/problem', search: asked }}>card</Link>
          </OpensWindows>
          <Address />
        </WindowsProvider>
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByText('card'))
    const page = new URL(`http://x${screen.getByTestId('address').textContent}`)
    expect(page.pathname).toBe('/traces/ab')
    expect(page.searchParams.getAll('w')).toEqual(['/problem?service=web'])
    const at = new URLSearchParams(windowLocation('/problem?service=web', page.search).search)
    expect(at.get('range')).toBe('absolute')
    expect(at.get('from')).toBe('2026-11-27T13:39:41.000Z')
    expect(at.get('to')).toBe('2026-11-27T16:49:00.000Z')
    expect(at.get('env')).toBe('prod')
  })

  it('moves the console time only when a link asks for another range', () => {
    // The same range, as every link built from the page's own address carries.
    expect(pageTime('?range=1h&service=a', '?range=1h&w=/errors')).toBeNull()
    // No range: the window follows the page.
    expect(pageTime('?service=a', '?range=1h')).toBeNull()
    // A zoom inside a window, or a link to a moment.
    const zoomed = pageTime('?range=absolute&from=A&to=B', '?range=1h&w=/errors&app=shop')
    expect(zoomed?.get('range')).toBe('absolute')
    expect(zoomed?.get('from')).toBe('A')
    expect(zoomed?.get('to')).toBe('B')
    expect(zoomed?.getAll('w')).toEqual(['/errors'])
    expect(zoomed?.get('app')).toBe('shop')
    // Back to a preset: the old bounds go with it.
    const preset = pageTime('?range=6h', '?range=absolute&from=A&to=B')
    expect(preset?.get('range')).toBe('6h')
    expect(preset?.has('from')).toBe(false)
    expect(preset?.has('to')).toBe(false)
  })

  it('carries what is shared and keeps what is the window own', () => {
    const at = windowLocation('/errors?service=orders', '?app=shop&range=1h&w=/errors&page=3')
    expect(at.pathname).toBe('/errors')
    const search = new URLSearchParams(at.search)
    expect(search.get('service')).toBe('orders')
    expect(search.get('app')).toBe('shop')
    expect(search.get('range')).toBe('1h')
    // The stack and the page underneath's own state are not this window's.
    expect(search.has('w')).toBe(false)
    expect(search.has('page')).toBe(false)
  })

  it('reads every shape a navigator is handed', () => {
    expect(toParts('/traces/ab?x=1', { pathname: '/errors' })).toEqual({ pathname: '/traces/ab', search: '?x=1' })
    expect(toParts({ search: '?q=1' }, { pathname: '/errors' })).toEqual({ pathname: '/errors', search: '?q=1' })
    expect(toParts('?q=1', { pathname: '/errors' })).toEqual({ pathname: '/errors', search: '?q=1' })
  })

  it('opens what is a thing, and goes to what is a place', () => {
    for (const path of ['/errors', '/problem', '/services/orders', '/traces/ab12', '/transactions/view', '/tiers']) {
      expect(opensInWindow(path), path).toBe(true)
    }
    for (const path of ['/applications', '/applications/shop', '/map', '/admin/users', '/setup', '/']) {
      expect(opensInWindow(path), path).toBe(false)
    }
  })
})
