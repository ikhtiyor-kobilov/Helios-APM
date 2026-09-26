import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import { RealUsers } from './RealUsers'

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

function stub(apps: unknown[], overview: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (/\/rum\/[^?]+/.test(url)) return jsonResponse(200, { overview })
      if (url.includes('/rum')) return jsonResponse(200, { apps })
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

function renderPage() {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <QueryProvider>
          <RealUsers />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const vitals = (over: Record<string, unknown> = {}) => ({
  lcp_ms: 4600,
  inp_ms: 120,
  cls: 0.02,
  fcp_ms: 900,
  ttfb_ms: 300,
  load_p50_ms: 1800,
  load_p75_ms: 2600,
  ratings: { lcp: 'poor', inp: 'good', cls: 'good', fcp: 'good', ttfb: 'good' },
  ...over,
})

describe('RealUsers', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('shows how to start when no site sends anything', async () => {
    stub([], null)
    renderPage()
    expect(await screen.findByText('No site is sending browser data yet')).toBeInTheDocument()
    expect(screen.getByText(/rum\.js/)).toBeInTheDocument()
  })

  it('grades the vitals and names the page that earns a poor one', async () => {
    stub([{ service: 'shop-web', views: 120, error_views: 3, sessions: 40, error_rate: 0.025 }], {
      service: 'shop-web',
      views: 120,
      error_views: 3,
      sessions: 40,
      error_rate: 0.025,
      vitals: vitals(),
      pages: [
        {
          page: '/orders/:id',
          views: 80,
          error_views: 3,
          sessions: 30,
          error_rate: 0.0375,
          vitals: vitals(),
        },
      ],
      errors: [
        {
          type: 'TypeError',
          message: 'x is undefined',
          count: 3,
          sessions: 2,
          page: '/orders/:id',
          last_seen: new Date().toISOString(),
        },
      ],
      browsers: [{ name: 'Chrome', mobile: true, views: 90, lcp_ms: 5000 }],
    })
    renderPage()

    expect(await screen.findByText('Largest paint (LCP)')).toBeInTheDocument()
    expect(screen.getByText('Poor')).toBeInTheDocument()
    expect(screen.getByText('/orders/:id').closest('tr')?.querySelector('.rum-poor')?.textContent).toBe('4.60 s')
    expect(screen.getByText('x is undefined')).toBeInTheDocument()
    expect(screen.getByText('mobile')).toBeInTheDocument()
  })
})
