import { useEffect, useRef, useState } from 'react'

import { API_BASE, buildQuery } from '../lib/api'
import type { ChangeEvent } from '../lib/api'

/*
 * The live channel.
 *
 * EventSource rather than a socket: the traffic is one way, the browser
 * reconnects on its own with the last id it saw, and a stream that a proxy
 * understands is one fewer thing to debug at 3am.
 *
 * The stream is a notification, not a replacement for the queries. A `services`
 * frame says the rollup moved; what the console then shows is still the answer
 * for the window on screen, because the stream's own window is a fixed five
 * minutes and rendering it under a "last 6 hours" heading would be a lie.
 * Change events are different: they are exact, timestamped facts, so they are
 * delivered as they are.
 */

export interface StreamHandlers {
  /** The rollup changed. The payload is deliberately not passed: it covers the
   *  stream's window, not the one the user chose. */
  onServices?: () => void
  onChanges?: (changes: ChangeEvent[]) => void
}

export interface StreamState {
  connected: boolean
  /** True when the server said it has a change log behind it. */
  changesAvailable: boolean
  lastMessageAt: Date | null
}

export function useEventStream(handlers: StreamHandlers, env = ''): StreamState {
  const [state, setState] = useState<StreamState>({
    connected: false,
    changesAvailable: false,
    lastMessageAt: null,
  })

  // Handlers are new closures on every render; re-subscribing for that would
  // drop the connection several times a second under any state change.
  const handlersRef = useRef(handlers)
  handlersRef.current = handlers

  useEffect(() => {
    if (typeof EventSource === 'undefined') return

    const source = new EventSource(`${API_BASE}/stream${buildQuery({ env })}`)
    let live = true

    const seen = () => {
      if (live) setState((previous) => ({ ...previous, connected: true, lastMessageAt: new Date() }))
    }

    source.addEventListener('hello', (event) => {
      seen()
      const payload = parse<{ changes?: boolean }>(event)
      if (live && payload) {
        setState((previous) => ({ ...previous, changesAvailable: payload.changes === true }))
      }
    })

    source.addEventListener('services', () => {
      seen()
      handlersRef.current.onServices?.()
    })

    source.addEventListener('changes', (event) => {
      seen()
      const payload = parse<{ changes?: ChangeEvent[] }>(event)
      if (payload?.changes?.length) handlersRef.current.onChanges?.(payload.changes)
    })

    // EventSource reconnects by itself, carrying Last-Event-ID. What it cannot
    // do is tell the operator the console is no longer live, which is the one
    // thing that matters on a screen nobody is touching.
    source.onerror = () => {
      if (live) setState((previous) => ({ ...previous, connected: false }))
    }

    return () => {
      live = false
      source.close()
    }
  }, [env])

  return state
}

function parse<T>(event: Event): T | null {
  const data = (event as MessageEvent<string>).data
  if (!data) return null
  try {
    return JSON.parse(data) as T
  } catch {
    // A frame the console cannot read is a bug on the other side of the wire,
    // and dropping it beats tearing down a working stream.
    return null
  }
}
