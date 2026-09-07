import { describe, expect, it, vi } from 'vitest'
import { act, render, screen } from '@testing-library/react'

import type { TraceSpan } from '../lib/api'
import { buildWaterfall } from './waterfall'
import { TraceReplay } from './TraceReplay'

/*
 * The replay control, through the one thing it exists for: at a moment inside
 * the trace it shows what had happened *by then*, and not the whole trace's
 * failures at t=0.
 */

function at(id: string, parent: string, offsetMs: number, durationMs: number, extra: Partial<TraceSpan> = {}): TraceSpan {
  return {
    span_id: id,
    parent_span_id: parent,
    service: 'checkout',
    service_version: 'v1',
    operation: 'POST /checkout',
    kind: 'server',
    start: new Date(Date.parse('2026-09-02T10:00:00.000Z') + offsetMs).toISOString(),
    duration_ns: durationMs * 1_000_000,
    status: 'ok',
    ...extra,
  }
}

const waterfall = buildWaterfall([
  at('root', '', 0, 100),
  at('db', 'root', 20, 10, { service: 'postgres', operation: 'SELECT', status: 'error' }),
  at('pay', 'root', 80, 15, { service: 'payments', operation: 'POST /charge', status: 'error' }),
])

describe('TraceReplay', () => {
  it('starts at the end of the trace, where the waterfall already is', () => {
    render(<TraceReplay waterfall={waterfall} />)
    expect(screen.getByText(/Gone wrong so far \(2\)/)).toBeInTheDocument()
  })

  it('shows only the failures up to the cursor when scrubbed back', async () => {
    render(<TraceReplay waterfall={waterfall} />)
    const scrub = screen.getByLabelText('Trace replay position')

    // Stops are 0, 20ms, 30ms, 80ms, 95ms, 100ms — index 2 is just after the
    // database span failed and long before the payment one.
    fireChange(scrub, '2')

    expect(await screen.findByText(/Gone wrong so far \(1\)/)).toBeInTheDocument()
    expect(screen.getByText(/postgres SELECT failed/)).toBeInTheDocument()
    expect(screen.queryByText(/payments POST \/charge failed/)).not.toBeInTheDocument()
  })

  it('reports the cursor up so the waterfall can dim what has not happened', async () => {
    const onCursor = vi.fn()
    render(<TraceReplay waterfall={waterfall} onCursor={onCursor} />)
    // At the end there is nothing to dim, which is null rather than a number.
    expect(onCursor).toHaveBeenLastCalledWith(null)

    fireChange(screen.getByLabelText('Trace replay position'), '1')
    expect(onCursor).toHaveBeenLastCalledWith(20_000_000)
  })

  it('marks the investigation’s first bad event above a plain error', async () => {
    render(<TraceReplay waterfall={waterfall} firstBadSpanID="db" />)
    expect(screen.getByText(/first bad event: postgres SELECT/)).toBeInTheDocument()
  })
})

/** Range inputs need a native change event; userEvent's typing does not move a
 *  slider. */
function fireChange(element: HTMLElement, value: string) {
  const input = element as HTMLInputElement
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set
  act(() => {
    setter?.call(input, value)
    input.dispatchEvent(new Event('change', { bubbles: true }))
    input.dispatchEvent(new Event('input', { bubbles: true }))
  })
}
