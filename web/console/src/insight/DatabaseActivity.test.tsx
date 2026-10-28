import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { DatabaseActivity as Activity } from '../lib/api'
import { DatabaseActivity, planLines } from './DatabaseActivity'

/*
 * A database's own activity on its panel: what its sessions waited on, and
 * its costliest statements with the plan the database chose for them.
 */

const plan = JSON.stringify([
  {
    Plan: {
      'Node Type': 'ModifyTable',
      'Relation Name': 'orders',
      'Total Cost': 8.31,
      'Plan Rows': 0,
      Plans: [{ 'Node Type': 'Index Scan', 'Index Name': 'orders_pkey', 'Relation Name': 'orders', 'Total Cost': 8.31, 'Plan Rows': 1 }],
    },
  },
])

const activity: Activity = {
  range: { from: '', to: '' },
  collected: true,
  samples: 10,
  wait_states: [
    { type: 'Lock', event: 'transactionid', samples: 6, share: 0.6 },
    { type: 'CPU', event: '', samples: 4, share: 0.4 },
  ],
  queries: [
    {
      query_id: '77',
      query: 'UPDATE orders SET state = ? WHERE id = ?',
      calls: 4,
      total_ms: 75.9,
      mean_ms: 19,
      rows: 4,
      blocks_read: 0,
      blocks_hit: 38,
      plan,
      wait: { type: 'Lock', event: 'transactionid', samples: 4, share: 0 },
      last_seen: '',
    },
  ],
}

function stub(status: number, body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({ ok: status < 400, status, statusText: '', json: async () => body }) as Response),
  )
}

afterEach(() => vi.unstubAllGlobals())

function show() {
  render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <QueryProvider>
          <DatabaseActivity name="orders-db" />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('DatabaseActivity', () => {
  it('shows what sessions waited on and the costliest statements with their plans', async () => {
    stub(200, activity)
    show()
    const waits = await screen.findByRole('list', { name: 'Wait states' })
    expect(within(waits).getByText('Lock · transactionid')).toBeInTheDocument()
    expect(within(waits).getByText('60%')).toBeInTheDocument()
    expect(screen.getByTitle('UPDATE orders SET state = ? WHERE id = ?')).toBeInTheDocument()
    expect(screen.getByText('waits on Lock · transactionid')).toBeInTheDocument()

    await userEvent.click(screen.getByText('Plan'))
    expect(screen.getByText(/Index Scan using orders_pkey on orders/)).toBeInTheDocument()
  })

  it('says how to turn it on when the receiver sends nothing', async () => {
    stub(200, { ...activity, collected: false, samples: 0, wait_states: [], queries: [] })
    show()
    expect(await screen.findByText(/query_sample_collection/)).toBeInTheDocument()
  })

  it('draws nothing for a database the reader may not see', async () => {
    stub(404, { error: { code: 'not_found', message: 'no database' } })
    const { container } = render(
      <MemoryRouter>
        <I18nProvider initial="en">
          <QueryProvider>
            <DatabaseActivity name="orders-db" />
          </QueryProvider>
        </I18nProvider>
      </MemoryRouter>,
    )
    await new Promise((r) => setTimeout(r, 50))
    expect(container.textContent).toBe('')
  })
})

describe('planLines', () => {
  it('reads a plan tree as indented lines, with the scan and its index', () => {
    expect(planLines(plan)).toEqual([
      { depth: 0, text: 'ModifyTable on orders', cost: 8.31, rows: 0, seq: false },
      { depth: 1, text: 'Index Scan using orders_pkey on orders', cost: 8.31, rows: 1, seq: false },
    ])
    expect(planLines('not json')).toEqual([])
  })
})
