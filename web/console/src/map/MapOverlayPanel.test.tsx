import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { MemoryRouter } from 'react-router'

import { MapOverlayPanel } from './MapOverlayPanel'
import { I18nProvider } from '../i18n/I18nProvider'
import type { ServiceOverlay } from './overlays'
import type { Alert, SLO } from '../lib/api'

function show(overlay: ServiceOverlay | undefined) {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <MapOverlayPanel overlay={overlay} search="?range=1h" />
      </I18nProvider>
    </MemoryRouter>,
  )
}

const firing = {
  fingerprint: 'fp',
  rule_id: 1,
  rule: 'checkout errors',
  severity: 'critical',
  service: 'checkout',
  phase: 'firing',
  summary: 'error rate 12% over 5%',
  value: 0.12,
  since: '2026-09-14T10:00:00Z',
} satisfies Alert

const objective = (remaining: number, burn: number): SLO => ({
  id: 3,
  name: 'checkout availability',
  service: 'checkout',
  environment: 'production',
  kind: 'availability',
  objective: 0.999,
  window_days: 30,
  enabled: true,
  budget: {
    total: 1000, good: 990, bad: 10, sli: 0.99, allowed: 1, remaining: 0,
    remaining_fraction: remaining, window_burn_rate: 1, current_burn_rate: burn, summary: '',
  },
})

describe('the map overlay panel', () => {
  it('renders nothing when nothing happened to the node', () => {
    const { container } = show({ alerts: [], severity: null, deploys: 0 })
    expect(container.firstChild).toBeNull()
  })

  it('leads with what is firing and links on to the alerts page', () => {
    show({ alerts: [firing], severity: 'critical', deploys: 0 })
    expect(screen.getByText('error rate 12% over 5%')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Open alerts/ })).toHaveAttribute(
      'href',
      expect.stringContaining('/alerts'),
    )
  })

  it('says how much budget is left, and how much is overspent', () => {
    show({ alerts: [], severity: null, deploys: 0, slo: objective(0.42, 1) })
    expect(screen.getByText(/42% left of checkout availability/)).toBeInTheDocument()

    show({ alerts: [], severity: null, deploys: 0, slo: objective(-0.2, 1) })
    // Not clamped at zero: how far past the budget a service is is the number
    // that decides whether to stop shipping.
    expect(screen.getByText(/20% past the budget/)).toBeInTheDocument()
  })

  it('mentions the burn rate only when it is above what the objective affords', () => {
    show({ alerts: [], severity: null, deploys: 0, slo: objective(0.9, 1) })
    expect(screen.queryByText(/burning/)).toBeNull()

    show({ alerts: [], severity: null, deploys: 0, slo: objective(0.9, 4.2) })
    expect(screen.getByText(/burning 4.2×/)).toBeInTheDocument()
  })

  it('names the deploy that a failure might be explained by', () => {
    show({
      alerts: [],
      severity: null,
      deploys: 2,
      lastDeploy: {
        id: 9,
        kind: 'deploy',
        service: 'checkout',
        environment: 'production',
        version: '1.5.0',
        occurred_at: new Date(Date.now() - 4 * 60_000).toISOString(),
      },
    })
    expect(screen.getByText(/2 deploys in this window/)).toBeInTheDocument()
    expect(screen.getByText(/version 1.5.0/)).toBeInTheDocument()
  })
})
