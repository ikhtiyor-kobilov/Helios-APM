import { describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import type { Dashboard } from '../lib/api'
import { ConfirmProvider } from '../ui/Confirm'
import { ToastProvider } from '../ui/Toast'
import { DashboardView } from './DashboardView'

let saved: Dashboard
const updates: unknown[] = []

vi.mock('../auth/AuthProvider', () => ({ useAuth: () => ({ principal: { user: { id: 7 } } }) }))
vi.mock('../state/query', () => ({
  useQueryState: () => ({ range: { id: '1h', step: '1m' }, env: '', refresh: { ms: 0 }, services: { data: { services: [{ name: 'orders' }, { name: 'checkout' }] } } }),
  useWindowResolver: () => () => ({ from: '2026-12-21T00:00:00Z', to: '2026-12-21T01:00:00Z' }),
}))
// The charts are PanelChart's own concern; here only their titles are drawn.
vi.mock('./PanelChart', async (original) => ({
  ...(await original<typeof import('./PanelChart')>()),
  PanelChart: () => null,
}))
vi.mock('../lib/api', async (original) => ({
  ...(await original<typeof import('../lib/api')>()),
  getDashboard: vi.fn(async () => saved),
  getMetricNames: vi.fn(async () => ({ names: [] })),
  updateDashboard: vi.fn(async (id: number, input: Partial<Dashboard>) => {
    updates.push(input)
    saved = { ...saved, ...input, id }
    return saved
  }),
}))

function renderAt(url: string) {
  return render(
    <MemoryRouter initialEntries={[url]}>
      <I18nProvider initial="en">
        <ToastProvider>
          <ConfirmProvider>
            <Routes>
              <Route path="/dashboards/:id" element={<DashboardView />} />
            </Routes>
          </ConfirmProvider>
        </ToastProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('DashboardView', () => {
  it('lets its owner add, reorder and save charts', async () => {
    saved = { id: 3, name: 'checkout', panels: [{ kind: 'red', service: 'orders', signal: 'rate' }], shared: false, owner_id: 7, owner: 'me', created_at: '', updated_at: '' }
    const user = userEvent.setup()
    renderAt('/dashboards/3?edit=1')

    await screen.findByRole('group', { name: 'Add a chart' })
    await user.click(screen.getByRole('button', { name: 'Add' }))
    // The new one (requests of every service) goes last; move it first.
    await user.click(screen.getByRole('button', { name: 'Move “Requests · all services” up' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(updates.at(-1)).toEqual({
        name: 'checkout',
        shared: false,
        panels: [
          { kind: 'red', signal: 'rate' },
          { kind: 'red', service: 'orders', signal: 'rate' },
        ],
      }),
    )
  })

  it("offers somebody else's shared dashboard as a copy, not an editor", async () => {
    saved = { id: 4, name: 'theirs', panels: [], shared: true, owner_id: 9, owner: 'ada', created_at: '', updated_at: '' }
    renderAt('/dashboards/4?edit=1')
    const header = (await screen.findByRole('heading', { name: 'theirs' })).closest('header')!
    expect(within(header).getByRole('button', { name: 'Copy to my dashboards' })).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Add a chart' })).toBeNull()
  })
})
