import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { useEventStream } from './useEventStream'

/*
 * EventSource does not exist in jsdom, which is convenient: the fake below is
 * the whole contract the console depends on, and writing it down is how that
 * contract stays small.
 */

class FakeEventSource {
  static instances: FakeEventSource[] = []

  readonly url: string
  readonly listeners = new Map<string, ((event: MessageEvent<string>) => void)[]>()
  onerror: (() => void) | null = null
  closed = false

  constructor(url: string) {
    this.url = url
    FakeEventSource.instances.push(this)
  }

  addEventListener(name: string, handler: (event: MessageEvent<string>) => void) {
    this.listeners.set(name, [...(this.listeners.get(name) ?? []), handler])
  }

  close() {
    this.closed = true
  }

  emit(name: string, data: unknown) {
    const payload = new MessageEvent(name, { data: JSON.stringify(data) })
    for (const handler of this.listeners.get(name) ?? []) handler(payload)
  }

  emitRaw(name: string, data: string) {
    const payload = new MessageEvent(name, { data })
    for (const handler of this.listeners.get(name) ?? []) handler(payload)
  }
}

function useFakeEventSource() {
  FakeEventSource.instances = []
  vi.stubGlobal('EventSource', FakeEventSource)
  return () => FakeEventSource.instances[FakeEventSource.instances.length - 1]!
}

afterEach(() => {
  vi.unstubAllGlobals()
})

const change = {
  id: 7,
  kind: 'deploy',
  service: 'payment',
  environment: 'production',
  version: 'v2.4.1',
  occurred_at: '2026-09-02T14:20:37Z',
}

describe('the live stream', () => {
  it('subscribes to the stream for the selected environment', () => {
    const latest = useFakeEventSource()
    renderHook(() => useEventStream({}, 'production'))

    expect(latest().url).toBe('/api/v1/stream?env=production')
  })

  it('reports itself live once the server has said hello', async () => {
    const latest = useFakeEventSource()
    const { result } = renderHook(() => useEventStream({}))

    expect(result.current.connected).toBe(false)

    act(() => latest().emit('hello', { version: 'test', changes: true }))

    await waitFor(() => expect(result.current.connected).toBe(true))
    expect(result.current.changesAvailable).toBe(true)
    expect(result.current.lastMessageAt).not.toBeNull()
  })

  it('says when the server has no change log behind it', async () => {
    const latest = useFakeEventSource()
    const { result } = renderHook(() => useEventStream({}))

    act(() => latest().emit('hello', { version: 'test', changes: false }))

    await waitFor(() => expect(result.current.connected).toBe(true))
    expect(result.current.changesAvailable).toBe(false)
  })

  it('passes a rollup frame on as a notification, not as data', async () => {
    // The stream's window is a fixed five minutes; rendering it under the
    // window the user chose would be a lie, so the frame only says "look
    // again".
    const latest = useFakeEventSource()
    const onServices = vi.fn()
    renderHook(() => useEventStream({ onServices }))

    act(() => latest().emit('services', { services: [{ name: 'checkout' }] }))

    await waitFor(() => expect(onServices).toHaveBeenCalledTimes(1))
    expect(onServices).toHaveBeenCalledWith()
  })

  it('delivers change events as they land', async () => {
    const latest = useFakeEventSource()
    const onChanges = vi.fn()
    renderHook(() => useEventStream({ onChanges }))

    act(() => latest().emit('changes', { changes: [change] }))

    await waitFor(() => expect(onChanges).toHaveBeenCalledTimes(1))
    expect(onChanges.mock.calls[0]![0]).toEqual([change])
  })

  it('ignores a frame it cannot parse rather than tearing down the stream', async () => {
    const latest = useFakeEventSource()
    const onChanges = vi.fn()
    const { result } = renderHook(() => useEventStream({ onChanges }))

    act(() => latest().emitRaw('changes', 'not json'))
    act(() => latest().emit('changes', { changes: [change] }))

    await waitFor(() => expect(onChanges).toHaveBeenCalledTimes(1))
    expect(result.current.connected).toBe(true)
    expect(latest().closed).toBe(false)
  })

  it('reports a dropped connection', async () => {
    const latest = useFakeEventSource()
    const { result } = renderHook(() => useEventStream({}))

    act(() => latest().emit('hello', { changes: true }))
    await waitFor(() => expect(result.current.connected).toBe(true))

    act(() => latest().onerror?.())
    await waitFor(() => expect(result.current.connected).toBe(false))
  })

  it('does not resubscribe when the handlers change identity', () => {
    // Handlers are new closures on every render. Resubscribing for that would
    // drop the connection several times a second under any state change.
    const latest = useFakeEventSource()
    const { rerender } = renderHook(() => useEventStream({ onServices: () => {} }))

    rerender()
    rerender()

    expect(FakeEventSource.instances).toHaveLength(1)
    expect(latest().closed).toBe(false)
  })

  it('closes the connection when it goes away', () => {
    const latest = useFakeEventSource()
    const { unmount } = renderHook(() => useEventStream({}))

    unmount()

    expect(latest().closed).toBe(true)
  })

  it('resubscribes when the environment changes', () => {
    useFakeEventSource()
    const { rerender } = renderHook(({ env }) => useEventStream({}, env), {
      initialProps: { env: '' },
    })

    rerender({ env: 'staging' })

    expect(FakeEventSource.instances).toHaveLength(2)
    expect(FakeEventSource.instances[0]!.closed).toBe(true)
    expect(FakeEventSource.instances[1]!.url).toBe('/api/v1/stream?env=staging')
  })
})
