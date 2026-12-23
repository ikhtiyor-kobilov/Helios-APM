import type { Phrase } from '../i18n/phrase'
import type { IncidentEvent } from '../lib/api'

type Translate = (key: string, params?: Record<string, string | number>) => string
type Say = (phrase: Phrase | null | undefined, english?: string) => string

/*
 * A timeline row in the reader's language.
 *
 * The server stores a row's text in English, for the API and the logs, and
 * puts what a console needs to say it otherwise in the metadata: the status
 * it moved between, who it was given to, why a system row was written, the
 * alert's summary as a catalogue phrase. Rows stored before a reason was
 * recorded are recognised by their exact English text, as playbook steps
 * are. What a person wrote is shown as they wrote it.
 */

const RECOVERED = 'the alert recovered, so the incident was resolved'
const REFIRED = 'the alert fired again: '

/** The status keys, listed one by one so the catalogue coverage test sees them. */
const STATUS_KEYS: Record<string, string> = {
  open: 'incident.state.open',
  acknowledged: 'incident.state.acknowledged',
  mitigated: 'incident.state.mitigated',
  resolved: 'incident.state.resolved',
}

export function incidentStatusLabel(t: Translate, status: string): string {
  const key = STATUS_KEYS[status]
  return key ? t(key) : status
}

function phraseOf(raw: string | undefined): Phrase | null {
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as Phrase
    return typeof parsed?.key === 'string' ? parsed : null
  } catch {
    return null
  }
}

export function eventText(t: Translate, say: Say, event: IncidentEvent): string {
  const meta = event.metadata ?? {}
  switch (event.kind) {
    case 'status':
      if (meta.reason === 'alert_recovered' || event.text === RECOVERED) return t('incident.event.recovered')
      if (meta.reason === 'alert_removed') return t('incident.event.alertRemoved')
      if (meta.from && meta.to) {
        return t('incident.event.statusChange', {
          from: incidentStatusLabel(t, meta.from),
          to: incidentStatusLabel(t, meta.to),
        })
      }
      return event.text
    case 'alert': {
      if (meta.reason === 'unmeasured') return t('incident.event.unmeasured')
      if (meta.reason === 'refired') {
        return t('incident.event.refired', { summary: say(phraseOf(meta.phrase), meta.summary ?? '') })
      }
      if (event.text.startsWith(REFIRED)) return t('incident.event.refired', { summary: event.text.slice(REFIRED.length) })
      return say(phraseOf(meta.phrase), event.text)
    }
    case 'detected':
      return say(phraseOf(meta.phrase), event.text)
    case 'assigned':
      if (meta.assignee === undefined) return event.text
      return meta.assignee.trim() ? t('incident.event.assignedTo', { who: meta.assignee }) : t('incident.event.unassigned')
    default:
      return event.text
  }
}
