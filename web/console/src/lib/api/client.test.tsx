import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, act } from '@testing-library/react'

import { I18nProvider } from '../../i18n/I18nProvider'
import { ConnectionBanner } from '../../shell/ConnectionBanner'
import { ApiError, apiGet, CONNECTION_EVENT, connectionState } from './client'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const ok = () => vi.fn(async () => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } }))

describe('send when nothing answers', () => {
  it('turns an unreachable server into a network ApiError and reports the connection down, then back', async () => {
    const events: boolean[] = []
    const listen = (event: Event) => events.push((event as CustomEvent).detail.down)
    window.addEventListener(CONNECTION_EVENT, listen)

    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch') }))
    const failure = await apiGet('/health').catch((error: unknown) => error)
    expect(failure).toBeInstanceOf(ApiError)
    expect((failure as ApiError).code).toBe('network')
    expect(connectionState().down).toBe(true)

    vi.stubGlobal('fetch', ok())
    await apiGet('/health')
    expect(connectionState().down).toBe(false)
    expect(events).toEqual([true, false])
    window.removeEventListener(CONNECTION_EVENT, listen)
  })

  it('counts the proxy’s 502 as the API being down', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 502 })))
    await expect(apiGet('/health')).rejects.toMatchObject({ status: 502 })
    expect(connectionState().down).toBe(true)
    vi.stubGlobal('fetch', ok())
    await apiGet('/health')
  })

  it('gives up after the timeout with a timeout ApiError', async () => {
    vi.useFakeTimers()
    // The platform's own timer is out of the fake clock's reach, so the same
    // signal is built on setTimeout, which is not.
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const controller = new AbortController()
      setTimeout(() => controller.abort(new DOMException('timed out', 'TimeoutError')), ms)
      return controller.signal
    })
    vi.stubGlobal('fetch', vi.fn((_url: string, init: RequestInit) =>
      new Promise((_resolve, reject) => init.signal!.addEventListener('abort', () => reject(init.signal!.reason))),
    ))
    const pending = apiGet('/slow').catch((error: unknown) => error)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(await pending).toMatchObject({ code: 'timeout' })
    vi.useRealTimers()
    vi.stubGlobal('fetch', ok())
    await apiGet('/health')
  })

  it('passes the caller’s own abort through untouched and keeps the connection up', async () => {
    vi.stubGlobal('fetch', vi.fn((_url: string, init: RequestInit) =>
      new Promise((_resolve, reject) => init.signal!.addEventListener('abort', () => reject(new DOMException('gone', 'AbortError')))),
    ))
    const controller = new AbortController()
    const pending = apiGet('/x', { signal: controller.signal }).catch((error: unknown) => error)
    controller.abort()
    expect((await pending as Error).name).toBe('AbortError')
    expect(connectionState().down).toBe(false)
  })
})

describe('ConnectionBanner', () => {
  it('says the picture is old while the API is down, and nothing once it answers', async () => {
    render(
      <I18nProvider initial="en">
        <ConnectionBanner />
      </I18nProvider>,
    )
    expect(screen.getByRole('status')).toHaveTextContent('')

    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch') }))
    await act(() => apiGet('/health').catch(() => undefined))
    expect(screen.getByRole('status')).toHaveTextContent(/No connection to SIRIUS/)

    vi.stubGlobal('fetch', ok())
    await act(() => apiGet('/health'))
    expect(screen.getByRole('status')).toHaveTextContent('')
  })
})
