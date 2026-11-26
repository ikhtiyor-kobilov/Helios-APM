import { afterEach, describe, expect, it, vi } from 'vitest'

import { ApiError, apiGet, buildQuery, getRED, getServices, getTrace, getTraces } from './api'

function mockFetch(response: { status?: number; body: unknown }) {
  const fetchMock = vi.fn(async (_input: RequestInfo | URL) =>
    new Response(JSON.stringify(response.body), {
      status: response.status ?? 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  )
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('buildQuery', () => {
  it('drops parameters that were never set', () => {
    expect(buildQuery({ service: 'checkout', status: '', limit: undefined, env: null })).toBe(
      '?service=checkout',
    )
  })

  it('repeats a parameter given as a list, without its empty entries', () => {
    expect(buildQuery({ service: ['runbook-api', '', 'runbook-web'], tags: [] })).toBe('?service=runbook-api&service=runbook-web')
  })

  it('is empty rather than a bare question mark', () => {
    expect(buildQuery({})).toBe('')
  })

  it('keeps a zero, which is a value', () => {
    expect(buildQuery({ min_duration_ns: 0 })).toBe('?min_duration_ns=0')
  })
})

describe('apiGet', () => {
  it('requests a path relative to the serving origin', async () => {
    const fetchMock = mockFetch({ body: { status: 'ok', version: 'v1' } })

    await apiGet('/health')

    expect(fetchMock).toHaveBeenCalledWith('/api/v1/health', expect.objectContaining({ method: 'GET' }))
  })

  it('turns the API error envelope into an ApiError', async () => {
    mockFetch({ status: 400, body: { error: { code: 'bad_request', message: 'service is required' } } })

    await expect(apiGet('/metrics/red')).rejects.toMatchObject({
      name: 'ApiError',
      status: 400,
      code: 'bad_request',
      message: 'service is required',
    })
  })

  it('still fails usefully when the body is not the envelope', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('<html>502</html>', { status: 502, statusText: 'Bad Gateway' })),
    )

    const error = await apiGet('/services').catch((cause: unknown) => cause)

    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).status).toBe(502)
    expect((error as ApiError).message).toContain('502')
  })
})

describe('endpoints', () => {
  it('sends the window on the service rollup', async () => {
    const fetchMock = mockFetch({ body: { range: {}, services: [] } })

    await getServices({ from: '2026-08-31T11:45:00Z', to: '2026-08-31T12:00:00Z', env: 'production' })

    expect(fetchMock.mock.calls[0]?.[0]).toBe(
      '/api/v1/services?from=2026-08-31T11%3A45%3A00Z&to=2026-08-31T12%3A00%3A00Z&env=production',
    )
  })

  it('omits filters the caller left blank', async () => {
    const fetchMock = mockFetch({ body: { range: {}, traces: [] } })

    await getTraces({
      from: '2026-08-31T11:45:00Z',
      to: '2026-08-31T12:00:00Z',
      service: '',
      status: '',
      limit: 100,
    })

    const url = String(fetchMock.mock.calls[0]?.[0])
    expect(url).toContain('limit=100')
    expect(url).not.toContain('service=')
    expect(url).not.toContain('status=')
  })

  it('puts the trace id in the path, escaped', async () => {
    const fetchMock = mockFetch({ body: { trace_id: 'abc', spans: [] } })

    await getTrace('4bf92f3577b34da6a3ce929d0e0e4736')

    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/v1/traces/4bf92f3577b34da6a3ce929d0e0e4736')
  })

  it('sends the bucket width with a RED series, and no kind unless asked', async () => {
    const fetchMock = mockFetch({ body: { service: 'checkout', points: [] } })

    await getRED({
      from: '2026-08-31T11:45:00Z',
      to: '2026-08-31T12:00:00Z',
      service: 'checkout',
      step: '30s',
    })

    const url = String(fetchMock.mock.calls[0]?.[0])
    expect(url).toContain('/api/v1/metrics/red?')
    expect(url).toContain('service=checkout')
    expect(url).toContain('step=30s')
    expect(url).not.toContain('kind=')
  })
})
