import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Infrastructure } from './Infrastructure'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The hosts and containers under the services: is it the code, or the box?
 */

function stub(body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const hit = url.includes('/infrastructure') ? body : {}
      return { ok: true, status: 200, statusText: '200', json: async () => hit }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

function show() {
  return render(
    <MemoryRouter initialEntries={['/infrastructure?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Infrastructure />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the infrastructure page', () => {
  it('lists hosts with what runs on them, and containers against their own limit', async () => {
    stub({
      range: { from: '2026-10-11T10:00:00Z', to: '2026-10-11T11:00:00Z' },
      step_seconds: 60,
      hosts: [
        {
          name: 'node-01', cpu: 0.92, memory: 0.4, disk: 0.6, saturated: true,
          last_seen: '2026-10-11T10:59:00Z', services: ['webshop'],
          series: [
            { timestamp: '2026-10-11T10:00:00Z', cpu: 0.5, memory: 0.4 },
            { timestamp: '2026-10-11T10:01:00Z', cpu: 0.92, memory: 0.41 },
          ],
        },
      ],
      containers: [
        { service: 'webshop', name: 'webshop_app.1', image: 'webshop:latest', host: 'node-01', cpu: 0.95, cpu_throttled: 0.4, saturated: true, last_seen: '2026-10-11T10:59:00Z' },
      ],
    })
    show()

    await waitFor(() => expect(screen.getByText('node-01', { selector: '.cell-name' })).toBeInTheDocument())
    expect(screen.getByText('1 host')).toBeInTheDocument()
    expect(screen.getByText('1 container')).toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'webshop' })[0]).toHaveAttribute('href', expect.stringContaining('/services/webshop'))
    expect(screen.getByRole('img', { name: 'CPU of node-01 over the window' })).toBeInTheDocument()
    // A quarter of periods at the quota is saturation, and the cell says so.
    await userEvent.click(screen.getByRole('tab', { name: /Containers/ }))
    const containers = screen.getByRole('table', { name: 'Containers' })
    expect(within(containers).getByText('40%')).toHaveClass('cell-bad')
  })

  it('finds a container by its name, its image or its machine', async () => {
    stub({
      hosts: [{ name: 'node-01', last_seen: '2026-10-11T10:59:00Z', saturated: false }],
      containers: [
        { service: 'webshop', name: 'webshop_app.1', image: 'webshop:latest', host: 'node-01', saturated: false, last_seen: '2026-10-11T10:59:00Z' },
        { service: 'cadvisor', name: 'cadvisor.1', image: 'gcr.io/cadvisor:v0.47', host: 'node-01', saturated: false, last_seen: '2026-10-11T10:59:00Z' },
      ],
    })
    show()

    await userEvent.click(await screen.findByRole('tab', { name: /Containers/ }))
    const containers = screen.getByRole('table', { name: 'Containers' })
    expect(within(containers).getByText('cadvisor')).toBeInTheDocument()

    await userEvent.type(screen.getByRole('searchbox'), 'webshop:')

    await waitFor(() => expect(within(screen.getByRole('table', { name: 'Containers' })).queryByText('cadvisor')).not.toBeInTheDocument())
    expect(within(screen.getByRole('table', { name: 'Containers' })).getAllByText('webshop').length).toBeGreaterThan(0)
  })

  it('names an image by its tag and keeps the digest out of the row', async () => {
    const pinned = 'registry.example/runbook/ui:f83053b1@sha256:c54e3bcbf26c7cac229ef2200ac3c4626b7ca145c5cf7ad69963b24ce5319f8d'
    stub({
      hosts: [],
      containers: [{ service: 'billing-web', name: 'runbook_ui.1', image: pinned, host: 'node-01', saturated: false, last_seen: '2026-10-11T10:59:00Z' }],
    })
    show()

    await userEvent.click(await screen.findByRole('tab', { name: /Containers/ }))
    const sub = within(screen.getByRole('table', { name: 'Containers' })).getByText(/runbook_ui\.1/)
    // A 64-character digest was most of the table's width.
    expect(sub).toHaveTextContent('runbook_ui.1 · registry.example/runbook/ui:f83053b1')
    expect(sub.textContent).not.toContain('sha256')
    expect(sub).toHaveAttribute('title', expect.stringContaining('@sha256:c54e3bcb'))
  })

  it('says what to run when nothing reports', async () => {
    stub({ range: { from: '', to: '' }, step_seconds: 60, hosts: [], containers: [] })
    show()
    await waitFor(() => expect(screen.getByText('No host or container metrics in this window')).toBeInTheDocument())
  })
})
