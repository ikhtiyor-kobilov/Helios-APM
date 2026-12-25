import { useMemo, useState } from 'react'
import { GeneralBadge } from '../ui/GeneralBadge'
import { Link, useLocation, useSearchParams } from 'react-router'

import { getChanges } from '../lib/api'
import type { ChangeEvent, ChangesResponse } from '../lib/api'
import { ApiError } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n, useT } from '../i18n/I18nProvider'
import { NameSearch, useFilteredPage } from '../ui/NameSearch'
import { Pager, isPageParam } from '../ui/Pager'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useAppMembers } from '../hooks/useAppMembers'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatDay, formatRelative } from '../lib/format'
import { webAddress } from '../lib/safeLink'
import { DeployVerdictMark, DeployVerdictReasons } from '../changes/DeployVerdict'
import { DeployCompare } from '../changes/DeployCompare'
import './logs.css'
import './changes.css'

/*
 * The deploy timeline.
 *
 * This is the other half of Change Intelligence: RCA joins a regression to a
 * change automatically, and this is where an operator goes to read the change
 * log directly — what shipped, when, by whom, and what it replaced.
 *
 * Events arriving on the live stream are merged in as they land, so the page
 * is correct without being refreshed. A deploy that happens while somebody is
 * looking at this page is exactly the deploy they need to see.
 */

/** The kinds worth filtering by, in the order they matter during an incident.
 *  Each one has a `changes.kind.<kind>` label in the catalogue; an event
 *  arriving with a kind outside this list is shown, and falls back to the key,
 *  which is at least greppable. */
const KINDS = ['deploy', 'rollback', 'config', 'feature_flag', 'scale', 'infrastructure', 'manual']

const CHANGES_PER_PAGE = 50

export function Changes() {
  const { t, tn } = useI18n()
  const { search } = useLocation()
  const [params, setParams] = useSearchParams()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh, liveChanges, live } = useQueryState()

  const service = params.get('service') ?? ''
  const kind = params.get('kind') ?? ''

  const timeline = useResource<ChangesResponse>(
    (signal) =>
      getChanges({ ...resolveWindow(), ...(service ? { service } : {}), ...(kind ? { kind } : {}) }, signal),
    [range.id, env, app, service, kind],
    live.connected ? 0 : refresh.ms,
  )

  // What the window returned, plus what has landed since, without duplicates.
  // A change delivered on the stream is inside the window by definition: it
  // happened now, and every window here ends now.
  const { members } = useAppMembers()
  const changes = useMemo(() => {
    const byId = new Map<number, ChangeEvent>()
    for (const change of timeline.data?.changes ?? []) byId.set(change.id, change)
    for (const change of liveChanges) {
      if (service && change.service !== service) continue
      // The stream is the estate's; inside an application only its own and
      // the service-less changes join the timeline, as the server returns.
      if (app && change.service && !(members ?? []).includes(change.service)) continue
      if (kind && !kind.split(',').includes(change.kind)) continue
      if (env && change.environment !== env) continue
      byId.set(change.id, change)
    }
    return [...byId.values()].sort(
      (a, b) => Date.parse(b.occurred_at) - Date.parse(a.occurred_at) || b.id - a.id,
    )
  }, [timeline.data, liveChanges, service, kind, env, app, members])

  const { filtered, shown, page } = useFilteredPage(
    changes,
    (change) => [change.service, change.title, change.version, change.author],
    CHANGES_PER_PAGE,
  )
  const days = groupByDay(shown)

  const setFilter = (key: string, value: string) => {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        if (value) next.set(key, value)
        else next.delete(key)
        for (const name of [...next.keys()]) if (isPageParam(name)) next.delete(name)
        return next
      },
      { replace: true },
    )
  }

  const unavailable = timeline.error instanceof ApiError && timeline.error.status === 503

  return (
    <>
      <PageHeader
        title={t('changes.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {timeline.data && <span>{tn('changes.count', changes.length, { count: changes.length })}</span>}
            {service && <Pill>{service}</Pill>}
            {live.connected && <span className="changes-live">{t('changes.live')}</span>}
          </>
        }
        actions={
          <>
            {changes.length > 0 && <NameSearch />}
            {service && (
              <Link className="button" to={{ pathname: '/changes', search: withoutParam(search, 'service') }}>
                {t('changes.allServices')}
              </Link>
            )}
          </>
        }
      />

      {/* A row of eight buttons, not a panel containing a row of eight
          buttons: this page is a filter and a list, and wrapping one control
          in its own titled card made a screen with nothing on it look like two
          empty things instead of one. */}
      <div className="changes-filters" role="group" aria-label={t('changes.filter.hint')}>
        <button
          type="button"
          className="button"
          aria-pressed={kind === ''}
          onClick={() => setFilter('kind', '')}
        >
          {t('changes.everything')}
        </button>
        {KINDS.map((choice) => (
          <button
            key={choice}
            type="button"
            className="button"
            aria-pressed={kind === choice}
            onClick={() => setFilter('kind', kind === choice ? '' : choice)}
          >
            {t(`changes.kind.${choice}`)}
          </button>
        ))}
      </div>

      <Panel title={t('changes.timeline')} subtitle={t('changes.timeline.hint')}>
        {timeline.loading ? (
          <Spinner label={t('changes.loading')} />
        ) : unavailable ? (
          <EmptyState
            title={t('changes.unavailable.title')}
            hint={t('changes.unavailable.hint')}
          />
        ) : timeline.error ? (
          <ErrorState error={timeline.error} onRetry={timeline.reload} />
        ) : changes.length === 0 ? (
          <EmptyState
            title={t('changes.empty.title')}
            hint={t('changes.empty.hint')}
          />
        ) : filtered.length === 0 ? (
          <EmptyState title={t('list.filter.none')} />
        ) : (
          <>
            <ol className="timeline">
              {days.map((day) => (
                <li key={day.label} className="timeline-day">
                  <h3 className="timeline-date">{dayHeading(t, day.label)}</h3>
                  <ol className="timeline-events">
                    {day.changes.map((change) => (
                      <ChangeRow
                        key={change.id}
                        change={change}
                        search={search}
                      />
                    ))}
                  </ol>
                </li>
              ))}
            </ol>
            <Pager page={page} />
          </>
        )}
      </Panel>
    </>
  )
}

function ChangeRow({ change, search }: { change: ChangeEvent; search: string }) {
  const [open, setOpen] = useState(false)
  // Before/after is a deploy's: a flag flip or a config change has no build
  // whose numbers changed at one instant.
  const comparable = change.kind === 'deploy' || change.kind === 'rollback'
  const [comparing, setComparing] = useState(false)
  const t = useT()
  const detail = [
    change.author && t('changes.by', { author: change.author }),
    // A deploy found in the telemetry says so in words below, with its trace.
    change.source !== 'telemetry' && change.source,
    change.environment,
  ]
    .filter(Boolean)
    .join(' · ')

  return (
    <li className={`timeline-event kind-${change.kind}`}>
      <span className="timeline-time num" title={change.occurred_at}>
        {formatClock(change.occurred_at)}
      </span>

      <span className="timeline-mark" aria-hidden="true" />

      <div className="timeline-body">
        <div className="timeline-head">
          {/* The API's own word for it, in the reader's language. It used
              to be printed raw, so a Russian console said `feature_flag`. */}
          <Pill title={t('changes.kind', { kind: change.kind })}>
            {t(`changes.kind.${change.kind}`)}
          </Pill>
          <Link
            className="timeline-service"
            to={{ pathname: `/services/${encodeURIComponent(change.service)}`, search }}
          >
            {change.service}
          </Link>
          <GeneralBadge service={change.service} />
          {change.version && (
            <span className="timeline-version num">
              {change.previous_version ? `${change.previous_version} → ${change.version}` : change.version}
            </span>
          )}
          {change.verdict && <DeployVerdictMark verdict={change.verdict} />}
          <span className="timeline-ago">{formatRelative(change.occurred_at)}</span>
        </div>

        {change.title && <p className="timeline-title">{change.title}</p>}
        {detail && <p className="timeline-detail">{detail}</p>}
        {change.source === 'telemetry' && (
          <p className="timeline-detail">
            {t('changes.fromTelemetry')}
            {change.metadata?.first_trace_id && (
              <>
                {' · '}
                <Link to={{ pathname: `/traces/${change.metadata.first_trace_id}`, search }}>{t('changes.firstTrace')}</Link>
              </>
            )}
          </p>
        )}

        {comparable && (
          <>
            <button
              type="button"
              className="timeline-more"
              aria-expanded={comparing}
              onClick={() => setComparing((was) => !was)}
            >
              {comparing ? t('compare.hide') : t('compare.show')}
            </button>
            {comparing && <DeployCompare change={change} />}
          </>
        )}

        {(change.description || change.commit_sha || hasLinks(change) || hasReasons(change)) && (
          <>
            <button
              type="button"
              className="timeline-more"
              aria-expanded={open}
              onClick={() => setOpen((was) => !was)}
            >
              {open ? t('changes.less') : t('changes.more')}
            </button>
            {open && (
              <div className="timeline-extra">
                {change.verdict && <DeployVerdictReasons verdict={change.verdict} />}
                {change.description && <p className="timeline-description">{change.description}</p>}
                {change.commit_sha && (
                  <p className="timeline-detail num">
                    {t('changes.commit', { sha: change.commit_sha.slice(0, 12) })}
                  </p>
                )}
                {hasLinks(change) && (
                  <ul className="timeline-links">
                    {Object.entries(change.links ?? {}).map(([label, href]) => (
                      <li key={label}>
                        {/* A link out of the console goes to a system nobody
                            here controls, so it opens in its own tab and
                            carries no referrer. */}
                        <a href={webAddress(href)} target="_blank" rel="noreferrer noopener">
                          {label}
                        </a>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </>
        )}
      </div>
    </li>
  )
}

interface Day {
  label: string
  changes: ChangeEvent[]
}

/** Groups changes by local calendar day, keeping the order they arrived in.
 *
 *  Local rather than UTC: somebody reading this is comparing it with when they
 *  were awake. */
function groupByDay(changes: ChangeEvent[]): Day[] {
  const days: Day[] = []
  for (const change of changes) {
    const label = dayLabel(change.occurred_at)
    const last = days[days.length - 1]
    if (last && last.label === label) last.changes.push(change)
    else days.push({ label, changes: [change] })
  }
  return days
}

/*
 * Grouping is by identity, rendering is by language.
 *
 * `dayLabel` used to return the words "Today" and "Yesterday" and `groupByDay`
 * grouped on them, which tied the grouping of the timeline to the language the
 * reader had picked. It returns a marker now — the two relative days, or the
 * formatted date, which is the same string for every event on that day — and
 * `dayHeading` turns it into words at the last moment.
 */
function dayLabel(instant: string): string {
  const date = new Date(instant)
  if (!Number.isFinite(date.getTime())) return 'unknown'

  const today = new Date()
  const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString()
  if (sameDay(date, today)) return 'today'

  const yesterday = new Date(today)
  yesterday.setDate(today.getDate() - 1)
  if (sameDay(date, yesterday)) return 'yesterday'

  return formatDay(date, true)
}

function dayHeading(t: (key: string) => string, label: string): string {
  if (label === 'today' || label === 'yesterday' || label === 'unknown') {
    return t(`changes.day.${label}`)
  }
  return label
}

function hasReasons(change: ChangeEvent): boolean {
  return (change.verdict?.operations ?? []).some((op) => op.verdict === 'regressed')
}

function hasLinks(change: ChangeEvent): boolean {
  return Object.keys(change.links ?? {}).length > 0
}

function withoutParam(search: string, key: string): string {
  const params = new URLSearchParams(search)
  params.delete(key)
  const query = params.toString()
  return query ? `?${query}` : ''
}
