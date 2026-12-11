import { useEffect, useState } from 'react'

import { useT } from '../i18n/I18nProvider'
import { CONNECTION_EVENT, connectionState } from '../lib/api/client'
import type { ConnectionState } from '../lib/api/client'
import { formatClock } from '../lib/format'

/*
 * A monitoring console that has lost its server still shows charts — the
 * last ones it drew — and an operator reading them at 03:00 takes a flat
 * line for a quiet system. This says the picture is old, and how old.
 *
 * The API client reports the change (no answer, or the proxy's 502/503/504);
 * the browser's own `offline` event says it sooner when the network itself
 * went. The next answer to any call — the tab status polls every minute —
 * takes it away.
 */
export function ConnectionBanner() {
  const t = useT()
  const [state, setState] = useState<ConnectionState>(connectionState)

  useEffect(() => {
    const changed = (event: Event) => setState((event as CustomEvent<ConnectionState>).detail)
    const offline = () => setState((current) => ({ ...current, down: true }))
    window.addEventListener(CONNECTION_EVENT, changed)
    window.addEventListener('offline', offline)
    return () => {
      window.removeEventListener(CONNECTION_EVENT, changed)
      window.removeEventListener('offline', offline)
    }
  }, [])

  // Always in the document, so the change is announced; empty while fine.
  return (
    <div className={state.down ? 'connection-banner' : undefined} role="status">
      {state.down && t('connection.lost', { time: formatClock(new Date(state.lastHeard)) })}
    </div>
  )
}
