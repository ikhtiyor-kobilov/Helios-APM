import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { TimeRangePicker } from './TimeRangePicker'

/*
 * The window picker, through the URL: every page reads the window from
 * there, so a pick that does not land in ?range/?from/?to did not happen.
 */

function Here() {
  const { search } = useLocation()
  return <p data-testid="here">{search}</p>
}

function renderAt(path: string) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({ ok: true, status: 200, statusText: '200', json: async () => ({ services: [] }) }) as Response),
  )
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <TimeRangePicker />
          <Routes>
            <Route path="*" element={<Here />} />
          </Routes>
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('TimeRangePicker', () => {
  it('picks a preset and drops a fixed window', async () => {
    renderAt('/?range=abs&from=2026-10-13T02:10:00Z&to=2026-10-13T02:40:00Z')
    await userEvent.click(screen.getByRole('button', { expanded: false }))
    await userEvent.click(screen.getByRole('button', { name: 'Last 3 hours' }))
    const search = screen.getByTestId('here').textContent ?? ''
    expect(search).toContain('range=3h')
    expect(search).not.toContain('from=')
  })

  it('applies a custom range as fixed instants', async () => {
    renderAt('/?range=1h')
    await userEvent.click(screen.getByRole('button', { expanded: false }))
    const [from, to] = screen.getAllByDisplayValue(/T/) as HTMLInputElement[]
    await userEvent.clear(from!)
    await userEvent.type(from!, '2026-10-13T02:10')
    await userEvent.clear(to!)
    await userEvent.type(to!, '2026-10-13T02:40')
    await userEvent.click(screen.getByRole('button', { name: 'Apply' }))
    const search = decodeURIComponent(screen.getByTestId('here').textContent ?? '')
    expect(search).toContain('range=abs')
    expect(search).toContain(`from=${new Date('2026-10-13T02:10').toISOString()}`)
  })

  it('refuses a window that ends before it starts', async () => {
    renderAt('/?range=1h')
    await userEvent.click(screen.getByRole('button', { expanded: false }))
    const [from, to] = screen.getAllByDisplayValue(/T/) as HTMLInputElement[]
    await userEvent.clear(from!)
    await userEvent.type(from!, '2026-10-13T03:00')
    await userEvent.clear(to!)
    await userEvent.type(to!, '2026-10-13T02:00')
    await userEvent.click(screen.getByRole('button', { name: 'Apply' }))
    expect(screen.getByRole('alert').textContent).toMatch(/at least a minute/)
  })

  it('steps a relative window back into a fixed one of the same width', async () => {
    renderAt('/?range=1h')
    await userEvent.click(screen.getByRole('button', { name: 'Same window, earlier' }))
    const params = new URLSearchParams(screen.getByTestId('here').textContent ?? '')
    expect(params.get('range')).toBe('abs')
    expect(Date.parse(params.get('to')!) - Date.parse(params.get('from')!)).toBe(3600_000)
  })
})
