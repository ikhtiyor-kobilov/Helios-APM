import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Performance } from './Performance'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * Performance: requests against baseline, the detectors' findings and the
 * error budget, for the selected application.
 */

const calls: string[] = []

function stub(anomalies: unknown[]) {
  calls.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      const json = (body: unknown) => ({ ok: true, status: 200, statusText: '200', json: async () => body })
      if (url.includes('/auth/me'))
        return json({
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'viewer', kind: 'user' },
          permissions: ['telemetry:read', 'slo:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      if (url.includes('/applications')) return json({ range: {}, applications: [{ name: 'shop', services: ['orders'] }], unassigned: [] })
      if (url.includes('/anomalies')) return json({ range: {}, anomalies })
      if (url.includes('/predictions')) return json({ range: {}, predictions: [] })
      if (url.includes('/slos')) return json({ slos: [] })
      return json({})
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

function show() {
  return render(
    <MemoryRouter initialEntries={['/performance?range=1h&app=shop&tab=anomalies']}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Performance />
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the performance page', () => {
  it('asks the detectors about the application, and lists what they found', async () => {
    stub([
      {
        subject: 'orders', service: 'orders', metric: 'p95', kind: 'anomaly', timestamp: new Date().toISOString(),
        baseline: 1, current: 3, deviation: 4, unit: 'ms', detector: 'holt-winters', severity: 'high', summary: 'p95 3× its band',
      },
    ])
    show()
    await waitFor(() => expect(screen.getByText('p95 3× its band')).toBeInTheDocument())
    expect(calls.some((url) => url.includes('/anomalies') && url.includes('app=shop'))).toBe(true)
    expect(calls.some((url) => url.includes('/predictions') && url.includes('app=shop'))).toBe(true)
    await userEvent.click(screen.getByRole('tab', { name: /Error budget/ }))
    expect(await screen.findByText('No objective covers these services')).toBeInTheDocument()
  })

  it('says no deviation when the detectors found none, and why a young series is not judged', async () => {
    stub([])
    show()
    await waitFor(() => expect(screen.getByText('No deviation from baseline in this window')).toBeInTheDocument())
    expect(screen.getByText(/four windows before this one/)).toBeInTheDocument()
  })
})
