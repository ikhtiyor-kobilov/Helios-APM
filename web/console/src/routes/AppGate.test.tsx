import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { AppPathSync, Home, ListGate, MapGate } from './AppGate'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

function Where() {
  const { pathname, search } = useLocation()
  return <div data-testid="where">{pathname + search}</div>
}

function mount(entry: string) {
  return render(
    <MemoryRouter initialEntries={[entry]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Routes>
            <Route path="/" element={<Home />} />
            <Route
              path="/applications"
              element={
                <ListGate>
                  <Where />
                </ListGate>
              }
            />
            <Route
              path="/applications/:name"
              element={
                <>
                  <AppPathSync />
                  <Where />
                </>
              }
            />
            <Route path="/services" element={<Where />} />
            <Route
              path="/map"
              element={
                <MapGate>
                  <div>the map</div>
                </MapGate>
              }
            />
          </Routes>
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

beforeEach(() => {
  // The shell asks for services and health; these routes need neither.
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({ ok: true, status: 200, statusText: '200', json: async () => ({ services: [] }) })),
  )
})
afterEach(() => vi.unstubAllGlobals())

describe('the application decides where the console opens', () => {
  it('opens on the applications when none is picked', async () => {
    mount('/')
    expect((await screen.findByTestId('where')).textContent).toBe('/applications')
  })

  it("opens on the picked application's overview, keeping the question", async () => {
    mount('/?app=shop&range=1h')
    expect((await screen.findByTestId('where')).textContent).toBe('/applications/shop?app=shop&range=1h')
  })

  it('sends an old link to the estate-wide map to the applications', async () => {
    mount('/map?range=1h')
    expect((await screen.findByTestId('where')).textContent).toBe('/applications?range=1h')
  })

  it('leaves the application behind on the list of them', async () => {
    mount('/applications?app=shop&range=1h')
    expect((await screen.findByTestId('where')).textContent).toBe('/applications?range=1h')
  })

  it("draws an application's map", async () => {
    mount('/map?app=shop')
    expect(await screen.findByText('the map')).toBeInTheDocument()
  })

  it('lets the path win over a disagreeing ?app=', async () => {
    mount('/applications/a?app=b')
    await vi.waitFor(() => expect(screen.getByTestId('where').textContent).toBe('/applications/a?app=a'))
  })

  it('selects the application its overview was opened by path', async () => {
    mount('/applications/shop?range=1h')
    await vi.waitFor(() => expect(screen.getByTestId('where').textContent).toBe('/applications/shop?range=1h&app=shop'))
  })
})
