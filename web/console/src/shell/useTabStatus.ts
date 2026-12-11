import { useEffect, useState } from 'react'

import { useAuth } from '../auth/AuthProvider'
import { getIncidents } from '../lib/api'

/*
 * The browser tab says when something is wrong: "(2) HELIOS" and a red dot on
 * the icon while incidents are unresolved. A console is mostly read from a
 * background tab, so unlike useResource this keeps polling while hidden — it
 * is one small PostgreSQL read a minute, not a ClickHouse query.
 *
 * The alert icon is a second <link rel="icon"> added after the first: the
 * browser shows the last one, and BrandMark keeps steering the first by the
 * hour, so taking this one away gives the day or night mark back unchanged.
 */

const TITLE = 'HELIOS'

export function useTabStatus(everyMs = 60_000) {
  const { can } = useAuth()
  const mayRead = can('incidents:read')
  const [open, setOpen] = useState(0)

  useEffect(() => {
    if (!mayRead) return
    const controller = new AbortController()
    const load = () =>
      getIncidents({ status: 'unresolved', limit: 100 }, controller.signal)
        .then((answer) => setOpen(answer.incidents?.length ?? 0))
        // A blip keeps the tab as it was; the next minute tries again.
        .catch(() => {})
    load()
    const timer = setInterval(load, everyMs)
    return () => {
      controller.abort()
      clearInterval(timer)
    }
  }, [everyMs, mayRead])

  useEffect(() => {
    document.title = open > 0 ? `(${open}) ${TITLE}` : TITLE
    return () => {
      document.title = TITLE
    }
  }, [open])

  const alerting = open > 0
  useEffect(() => {
    if (!alerting) return
    const link = document.createElement('link')
    link.rel = 'icon'
    link.type = 'image/svg+xml'
    link.href = '/favicon-alert.svg'
    document.head.appendChild(link)
    return () => link.remove()
  }, [alerting])
}
