import { useEffect } from 'react'

import { getConsoleRum } from '../lib/api/rum'
import { type RumAgent, startAgent } from './agent/agent'

/*
 * The console reports its own use to HELIOS when an operator marked a web RUM
 * app as the console's (Administration → RUM apps). Same origin, so no CORS
 * and no Content-Security-Policy change: the collector's /v1/ is behind the
 * gateway at this address.
 *
 * Started once per page, after sign-in: a key is not shown to a signed-out
 * visitor, and the login screen is not what anyone needs measured.
 */

let started: RumAgent | undefined
let asked = false

export function ConsoleRum() {
  useEffect(() => {
    if (asked) return
    asked = true
    getConsoleRum()
      .then((cfg) => {
        if (!cfg.enabled || !cfg.key || started) return
        started = startAgent({
          endpoint: window.location.origin,
          key: cfg.key,
          sampleRate: cfg.sample_rate,
        })
      })
      .catch(() => {
        // No RUM is a console that still works.
        asked = false
      })
  }, [])
  return null
}
