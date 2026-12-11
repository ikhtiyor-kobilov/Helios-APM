import { afterEach, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'

import { AccessMatrix } from './AccessMatrix'

/*
 * A cell is a yes or a no, and a screen reader has to hear which: aria-label
 * on a bare <span> is dropped by most of them, so the answer is real text.
 */

afterEach(() => vi.unstubAllGlobals())

it('reads each cell as allowed or not allowed', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: true,
      status: 200,
      json: async () => ({ permissions: ['telemetry:read'], roles: [{ role: 'admin', permissions: ['telemetry:read'] }, { role: 'viewer', permissions: [] }] }),
    })),
  )
  render(<AccessMatrix />)

  const allowed = await screen.findByText('Allowed')
  expect(allowed.closest('td')).not.toBeNull()
  expect(screen.getByText('Not allowed').closest('td')).not.toBeNull()
})
