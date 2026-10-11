import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ThresholdsEditor } from './ThresholdsEditor'
import { I18nProvider } from '../i18n/I18nProvider'
import type { TransactionHealth } from '../lib/api'

/*
 * The thresholds in force, where they came from, and — for an editor — fixed
 * ones in their place or back to the baseline.
 */

let requests: { method: string; url: string; body: unknown }[] = []

function stub() {
  requests = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      requests.push({
        method: init?.method ?? 'GET',
        url: String(input),
        body: init?.body ? JSON.parse(String(init.body)) : undefined,
      })
      return { ok: true, status: init?.method === 'DELETE' ? 204 : 200, statusText: 'ok', json: async () => ({}) }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const fromBaseline: TransactionHealth = {
  normal: 90, slow: 5, very_slow: 3, stalled: 2, failed: 0,
  baseline_ns: 100e6, slow_ns: 300e6, very_slow_ns: 500e6, stalled_ns: 1000e6,
}

function show(health: TransactionHealth, mayEdit = true, onChange = () => {}) {
  return render(
    <I18nProvider initial="en">
      <ThresholdsEditor service="gateway" name="POST /checkout" health={health} mayEdit={mayEdit} onChange={onChange} />
    </I18nProvider>,
  )
}

describe('the thresholds editor', () => {
  it('starts from the thresholds in force and saves fixed ones', async () => {
    stub()
    const onChange = vi.fn()
    show(fromBaseline, true, onChange)

    expect(screen.getByText('from the baseline')).toBeInTheDocument()
    const slow = screen.getByRole('spinbutton', { name: /Slow from/ })
    expect(slow).toHaveValue(300)

    await userEvent.clear(slow)
    await userEvent.type(slow, '250')
    await userEvent.click(screen.getByRole('button', { name: 'Use these thresholds' }))

    await waitFor(() => expect(onChange).toHaveBeenCalled())
    const put = requests.find((request) => request.method === 'PUT')
    expect(put?.url).toContain('/transaction-thresholds')
    expect(put?.body).toEqual({ service: 'gateway', name: 'POST /checkout', slow_ms: 250, very_slow_ms: 500, stalled_ms: 1000 })
    // On the baseline there is nothing to go back to.
    expect(screen.queryByRole('button', { name: 'Back to the baseline' })).not.toBeInTheDocument()
  })

  it('puts fixed thresholds back on the baseline', async () => {
    stub()
    show({ ...fromBaseline, static: true })
    expect(screen.getByText('fixed')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Back to the baseline' }))
    await waitFor(() => expect(requests.some((request) => request.method === 'DELETE')).toBe(true))
    expect(requests.find((request) => request.method === 'DELETE')?.url).toContain('service=gateway&name=POST+%2Fcheckout')
  })

  it('shows a viewer the thresholds but no form', () => {
    stub()
    show(fromBaseline, false)
    expect(screen.getByText('300 ms')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Use these thresholds' })).not.toBeInTheDocument()
  })
})
