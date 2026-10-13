import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { describe, expect, it, vi } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import type { BusinessTransaction } from '../lib/api'
import { TransactionTable } from './TransactionTable'

const tx: BusinessTransaction = {
  service: 'checkout',
  name: 'POST /pay',
  services: ['checkout', 'payment'],
  calls: 10,
  errors: 0,
  error_rate: 0,
  calls_per_sec: 1,
  latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6 },
}

function Where() {
  return <p data-testid="where">{useLocation().pathname}</p>
}

describe('TransactionTable', () => {
  it('holds a path up on the map without leaving the page', async () => {
    const onTrace = vi.fn()
    render(
      <MemoryRouter initialEntries={['/applications/shop']}>
        <I18nProvider initial="en">
          <TransactionTable rows={[tx]} search="" traced={null} onTrace={onTrace} />
          <Routes>
            <Route path="*" element={<Where />} />
          </Routes>
        </I18nProvider>
      </MemoryRouter>,
    )
    const button = screen.getByRole('button', { name: 'On map' })
    expect(button).toHaveAttribute('aria-pressed', 'false')
    await userEvent.click(button)
    expect(onTrace).toHaveBeenCalledWith(tx)
    // The row is a link to the transaction; the button inside it is not.
    expect(screen.getByTestId('where').textContent).toBe('/applications/shop')
  })
})
