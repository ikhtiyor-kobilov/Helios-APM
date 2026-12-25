import { useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { getIncidents } from '../lib/api'
import type { Incident } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { ruleTitle } from '../lib/ruleTitle'
import { severityLabel } from '../lib/severity'
import { freshIncidents, notifyState, shouldAnnounce } from './desktopNotify'
import { rememberedPreferences } from '../lib/preferences'
import { titleCrumbs } from './crumbs'

/*
 * The browser tab says when something is wrong: "(2) SIRIUS" and a red dot on
 * the icon while incidents are unresolved. A console is mostly read from a
 * background tab, so unlike useResource this keeps polling while hidden — it
 * is one small PostgreSQL read a minute, not a ClickHouse query.
 *
 * The alert icon is a second <link rel="icon"> added after the first: the
 * browser shows the last one, and BrandMark keeps steering the first by the
 * hour, so taking this one away gives the day or night mark back unchanged.
 */

const TITLE = 'SIRIUS'

/** Returns the unresolved incidents it read, for the rail's badge: one poll
 *  answers both, rather than the rail asking the same question again. */
export function useTabStatus(everyMs = 60_000): Incident[] | null {
  const { can } = useAuth()
  const mayRead = can('incidents:read')
  const [incidents, setIncidents] = useState<Incident[] | null>(null)
  const open = incidents?.length ?? 0
  const t = useT()
  const navigate = useNavigate()
  // Read inside the poll, which is set up once per permission.
  const announce = useRef<(incidents: Incident[]) => void>(() => {})
  const known = useRef<Set<number> | null>(null)
  announce.current = (incidents) => {
    const fresh = freshIncidents(known.current, incidents)
    known.current = new Set(incidents.map((incident) => incident.id))
    if (fresh.length === 0 || notifyState() !== 'on') return
    // Three at most: a storm of forty is one look at the incidents page, not
    // forty pop-ups to close.
    const prefs = rememberedPreferences()
    const loud = fresh.filter((incident) => shouldAnnounce(incident.severity, prefs, new Date()))
    for (const incident of loud.slice(0, 3)) {
      const shown = new Notification(t('desktop.incident.title', { severity: severityLabel(t, incident.severity).toLowerCase() }), {
        body: [ruleTitle(t, incident.title), incident.service].filter(Boolean).join(' — '),
        // The same incident is one notification, even from two open tabs.
        tag: `sirius-incident-${incident.id}`,
        icon: '/favicon-alert.svg',
      })
      shown.onclick = () => {
        window.focus()
        navigate(`/incidents/${incident.id}`)
        shown.close()
      }
    }
  }

  useEffect(() => {
    if (!mayRead) return
    const controller = new AbortController()
    const load = () =>
      getIncidents({ status: 'unresolved', limit: 100 }, controller.signal)
        .then((answer) => {
          setIncidents(answer.incidents ?? [])
          announce.current(answer.incidents ?? [])
        })
        // A blip keeps the tab as it was; the next minute tries again.
        .catch(() => {})
    load()
    const timer = setInterval(load, everyMs)
    return () => {
      controller.abort()
      clearInterval(timer)
    }
  }, [everyMs, mayRead])

  const { pathname, search } = useLocation()
  const page = titleCrumbs(pathname, search)
    .map((crumb) => (crumb.literal ? crumb.label : t(crumb.label)))
    .join(' · ')
  useEffect(() => {
    const named = page ? `${page} · ${TITLE}` : TITLE
    document.title = open > 0 ? `(${open}) ${named}` : named
    return () => {
      document.title = TITLE
    }
  }, [open, page])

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

  return mayRead ? incidents : null
}
