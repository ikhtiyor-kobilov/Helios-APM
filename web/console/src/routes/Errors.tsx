import { useCallback, useEffect, useMemo, useState } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'

import { getDatabases, getErrors } from '../lib/api'
import type { ErrorClass } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { failureHeadline, failureMessage } from '../analysis/failureText'
import { ExceptionsTable } from '../analysis/ExceptionsTable'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { SelectField } from '../ui/Field'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { Sections } from '../ui/Sections'
import { formatClock, formatCount, formatRelative } from '../lib/format'
import { ErrorDetail } from '../errors/ErrorDetail'
import { Chip, SlowRequests } from '../errors/SlowRequests'
import { TrendBars } from '../errors/TrendBars'
import { FACETS, addressOf, errorKey, hasFacet, isLive, sideOf, statusClass, sumTrends, transactionLabel, worstStatus } from '../errors/facets'
import type { Facet } from '../errors/facets'
import { StatementTable } from './Databases'
import '../problem/problem.css'
import '../transactions/transactions.css'
import '../errors/errors.css'
import './routes.css'

/*
 * Errors: what is failing, where, and since when — and, beside it, what is
 * slow, because "the page is broken" is one of the two as often as the other.
 *
 * The failures are an error tracker's list and detail side by side (Sentry,
 * Datadog Error Tracking): the list is one line of what the service said and
 * one of where, with a bar per slice of the window; the detail is the whole
 * row — message word for word, service, endpoint, URL, host, status, line of
 * code, stack — with the trace, the logs and the cause-and-fix card one
 * click away. Nothing needs a page of its own to be read.
 */

const LIMIT = 500

/** Wide enough for the list and the detail side by side. Narrower, the
 *  detail opens under the row it belongs to. */
const SPLIT_QUERY = '(min-width: 1180px)'

export function Errors() {
  const t = useT()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const [query] = useNameQuery()
  const [params, setParams] = useSearchParams()
  const service = params.get('service') ?? ''
  const setService = useCallback(
    (value: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set('service', value)
          else next.delete('service')
          return next
        },
        { replace: true },
      ),
    [setParams],
  )

  const loaded = useResource((signal) => getErrors({ ...resolveWindow(), limit: LIMIT }, signal), [range.id, env, app], refresh.ms)
  const all = useMemo(() => [...(loaded.data?.errors ?? [])].sort((a, b) => b.occurrences - a.occurrences), [loaded.data])
  // A row that only reports a failure from further down is that failure
  // again: not a kind of failure, and its count is not more failures.
  const causes = useMemo(() => all.filter((row) => !row.caused_by), [all])
  const services = useMemo(() => [...new Set(all.map((row) => row.service))].sort(), [all])
  const total = useMemo(() => causes.reduce((sum, row) => sum + row.occurrences, 0), [causes])
  const live = useMemo(() => causes.filter(isLive).length, [causes])
  const trend = useMemo(() => sumTrends(causes), [causes])
  const from = loaded.data?.range.from
  const to = loaded.data?.range.to

  const serviceField = (
    <SelectField
      label={t('common.service')}
      value={service}
      onChange={setService}
      options={[{ value: '', label: t('common.any') }, ...services.map((name) => ({ value: name, label: name }))]}
    />
  )

  return (
    <>
      <PageHeader
        title={t('errorsPage.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
          </>
        }
        actions={<NameSearch />}
      />

      {/* The failures' own read gates only what is made of it: the slow
          requests and statements are other reads, and open while it loads. */}
      {loaded.data && (
        <section className="errx-overview" aria-label={t('errx.overview')}>
          <dl className="errx-kpis">
            <Kpi label={t('errorsPage.stat.occurrences')} value={formatCount(total)} tone={total > 0 ? 'bad' : undefined} hint={t('errorsPage.stat.occurrences.hint')} />
            <Kpi label={t('errorsPage.stat.kinds')} value={formatCount(causes.length)} hint={t('errorsPage.stat.kinds.hint')} />
            <Kpi label={t('errx.stat.live')} value={formatCount(live)} tone={live > 0 ? 'bad' : 'ok'} hint={t('errx.stat.live.hint')} />
            <Kpi label={t('errorsPage.stat.services')} value={formatCount(services.length)} hint={t('errorsPage.stat.services.hint')} />
          </dl>
          {trend.length > 1 && (
            <figure className="errx-overview-trend">
              <figcaption>{t('errx.trend.title')}</figcaption>
              <TrendBars values={trend} height={48} label={t('errx.trend.all', { count: formatCount(total) })} />
              {from && to && (
                <div className="errx-axis">
                  <span>{formatClock(from, undefined, false)}</span>
                  <span>{formatClock(to, undefined, false)}</span>
                </div>
              )}
            </figure>
          )}
        </section>
      )}

      <Sections
        label={t('errorsPage.title')}
        sections={[
          {
            id: 'errors',
            label: t('errx.tab.errors'),
            count: causes.length,
            content:
              loaded.loading && !loaded.data ? (
                <Panel>
                  <Spinner label={t('errors.loading')} />
                </Panel>
              ) : loaded.error ? (
                <Panel>
                  <ErrorState error={loaded.error} onRetry={loaded.reload} />
                </Panel>
              ) : all.length === 0 ? (
                <Panel>
                  <EmptyState title={t('errors.none')} hint={t('errors.none.hint')} />
                </Panel>
              ) : (
                <ErrorBrowser rows={all} service={service} query={query} serviceField={serviceField} from={from} to={to} truncated={all.length >= LIMIT} />
              ),
          },
          {
            id: 'exceptions',
            label: t('exceptions.title'),
            content: (
              <Panel title={t('exceptions.title')} subtitle={t('exceptions.hint')} actions={serviceField} flush>
                <ExceptionsTable service={service} query={query} />
              </Panel>
            ),
          },
          {
            id: 'slow',
            label: t('errx.tab.slow'),
            content: (
              <Panel title={t('errx.tab.slow')} subtitle={t('errx.slow.hint')} actions={serviceField} flush>
                <SlowRequests service={service} query={query} />
              </Panel>
            ),
          },
          {
            id: 'sql',
            label: t('errx.tab.sql'),
            content: <SlowSql service={service} query={query} serviceField={serviceField} />,
          },
        ]}
      />
    </>
  )
}

function Kpi({ label, value, hint, tone }: { label: string; value: string; hint: string; tone?: 'bad' | 'ok' }) {
  return (
    <div className={tone ? `errx-kpi is-${tone}` : 'errx-kpi'} title={hint}>
      <dt>{label}</dt>
      <dd className="num">{value}</dd>
    </div>
  )
}

/*
 * The failures, filtered, as a list beside the selected one's detail.
 */
function ErrorBrowser({
  rows,
  service,
  query,
  serviceField,
  from,
  to,
  truncated,
}: {
  rows: ErrorClass[]
  service: string
  query: string
  serviceField: ReactNode
  from?: string
  to?: string
  truncated: boolean
}) {
  const t = useT()
  const wide = useMedia(SPLIT_QUERY)
  const [facet, setFacet] = useState<Facet | ''>('')
  const [withSymptoms, setWithSymptoms] = useState(false)
  const [picked, setPicked] = useState('')

  const matching = useMemo(
    () =>
      rows.filter(
        (row) =>
          (!service || row.service === service) &&
          matchesName(
            query,
            row.type ?? '',
            row.message ?? '',
            row.sample_message ?? '',
            row.log_message ?? '',
            row.operation,
            row.service,
            row.url ?? '',
            row.target ?? '',
            ...(row.hosts ?? []),
          ),
      ),
    [rows, service, query],
  )
  const symptoms = useMemo(() => matching.filter((row) => row.caused_by).length, [matching])
  const base = useMemo(() => (withSymptoms ? matching : matching.filter((row) => !row.caused_by)), [matching, withSymptoms])
  const shown = useMemo(() => (facet ? base.filter((row) => hasFacet(row, facet)) : base), [base, facet])

  // On a wide screen something is always open: the first row until another is
  // picked. Narrow, nothing opens until a row is tapped.
  const selected = shown.find((row) => errorKey(row) === picked) ?? (wide ? shown[0] : undefined)

  const onKey = (event: KeyboardEvent<HTMLUListElement>) => {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
    event.preventDefault()
    const at = selected ? shown.indexOf(selected) : -1
    const next = shown[Math.min(shown.length - 1, Math.max(0, at + (event.key === 'ArrowDown' ? 1 : -1)))]
    if (!next) return
    setPicked(errorKey(next))
    document.getElementById(rowId(next))?.focus()
  }

  return (
    <div className="errx-browser">
      <div className="errx-toolbar">
        <div className="errx-chips-row" role="group" aria-label={t('errx.filter.label')}>
          <Chip active={facet === ''} onClick={() => setFacet('')} label={t('errx.filter.all')} count={base.length} />
          {FACETS.map((f) => {
            const count = base.filter((row) => hasFacet(row, f)).length
            return count > 0 || facet === f ? <Chip key={f} active={facet === f} onClick={() => setFacet(f)} label={t(`errx.filter.${f}`)} count={count} /> : null
          })}
          {symptoms > 0 && (
            <label className="errx-toggle">
              <input type="checkbox" checked={withSymptoms} onChange={(event) => setWithSymptoms(event.target.checked)} />
              {t('errx.symptoms.show', { count: symptoms })}
            </label>
          )}
        </div>
        {serviceField}
      </div>
      {truncated && <p className="errx-note">{t('txs.truncated', { count: rows.length })}</p>}

      {shown.length === 0 ? (
        <Panel>
          <EmptyState title={t('errorsPage.filtered.none')} />
        </Panel>
      ) : (
        <div className={wide ? 'errx-split' : 'errx-split is-stacked'}>
          <ul className="errx-list" aria-label={t('errx.list.label')} onKeyDown={onKey}>
            {shown.map((row) => {
              const key = errorKey(row)
              const active = selected === row
              return (
                <li key={key} className={active ? 'errx-item is-active' : 'errx-item'}>
                  <ErrorRow row={row} active={active} onPick={() => setPicked(active && !wide ? '' : key)} />
                  {active && !wide && (
                    <div className="errx-inline">
                      <ErrorDetail row={row} from={from} to={to} />
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
          {wide && selected && (
            <aside className="errx-aside">
              <ErrorDetail row={selected} from={from} to={to} />
            </aside>
          )}
        </div>
      )}
    </div>
  )
}

function rowId(row: ErrorClass): string {
  return `errx-${hash(errorKey(row))}`
}

function hash(text: string): string {
  let h = 0
  for (let i = 0; i < text.length; i++) h = (h * 31 + text.charCodeAt(i)) | 0
  return (h >>> 0).toString(36)
}

/*
 * One failure in the list: what the service said on the first line, where on
 * the second, how often and how recently on the right.
 */
function ErrorRow({ row, active, onPick }: { row: ErrorClass; active: boolean; onPick: () => void }) {
  const t = useT()
  const headline = failureHeadline(t, row)
  const shown = failureMessage(row)
  const status = worstStatus(row)
  const side = sideOf(row)
  const address = addressOf(row)
  const message = shown && shown.text !== headline ? shown.text : ''

  return (
    <button type="button" id={rowId(row)} className="errx-row" aria-pressed={active} onClick={onPick}>
      <span className="errx-row-main">
        <span className="errx-row-head">
          {status > 0 && <span className={statusClass(status)}>{status}</span>}
          <span className="errx-row-title">{headline}</span>
          {row.caused_by && <span className="errx-tag">{t('errx.symptom')}</span>}
        </span>
        {message && (
          <span className="errx-row-msg" title={message}>
            {shown?.source === 'log' && <span className="failure-source">{t('failure.source.log')}</span>}
            {message}
          </span>
        )}
        <span className="errx-row-where">
          <span className={`errx-side errx-side-${side}`}>{t(`errx.kind.${side}`)}</span>
          <span className="errx-svc">{row.service}</span>
          <span className="errx-op" title={address || row.operation}>
            {address && row.operation !== address ? `${row.operation} · ${address}` : row.operation}
          </span>
          {row.transaction && transactionLabel(row.transaction) !== row.operation && (
            <span className="errx-txn" title={t('errx.detail.transaction')}>
              {transactionLabel(row.transaction)}
            </span>
          )}
          {row.hosts && row.hosts.length > 0 && <span className="errx-host">{row.hosts.join(', ')}</span>}
          {row.location && <span className="errx-loc">{row.location.split(' · ')[0]}</span>}
        </span>
      </span>
      <span className="errx-row-side">
        <span className="errx-count num">{formatCount(row.occurrences)}</span>
        {row.trend && row.trend.length > 1 && (
          <TrendBars values={row.trend} height={18} className="errx-row-trend" label={t('errx.trend.row', { count: formatCount(row.occurrences) })} />
        )}
        <span className="errx-when">{formatRelative(row.last_seen)}</span>
      </span>
    </button>
  )
}

/*
 * The database statements, slowest first, as the Databases page grades them:
 * the slow SQL beside the errors it so often causes.
 */
function SlowSql({ service, query, serviceField }: { service: string; query: string; serviceField: ReactNode }) {
  const t = useT()
  const { search } = useLocation()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const loaded = useResource((signal) => getDatabases(resolveWindow(), signal), [range.id, env, app], refresh.ms)
  const rows = useMemo(
    () =>
      (loaded.data?.statements ?? [])
        .filter((row) => (!service || row.service === service) && matchesName(query, row.statement, row.service, row.dependency))
        .sort((a, b) => b.stalled - a.stalled || b.very_slow - a.very_slow || b.slow - a.slow || b.p95_ns - a.p95_ns),
    [loaded.data, service, query],
  )
  return (
    <Panel
      title={t('errx.tab.sql')}
      subtitle={t('errx.sql.hint')}
      actions={
        <>
          <Link className="button" to={{ pathname: '/databases', search }}>
            {t('errx.sql.more')}
          </Link>
          {serviceField}
        </>
      }
      flush
    >
      {loaded.loading && !loaded.data ? (
        <Spinner />
      ) : loaded.error ? (
        <ErrorState error={loaded.error} onRetry={loaded.reload} />
      ) : rows.length === 0 ? (
        <EmptyState title={t('errx.sql.none')} hint={t('errx.sql.none.hint')} />
      ) : (
        <StatementTable rows={rows} search={search} />
      )}
    </Panel>
  )
}

/** Whether a media query matches, kept current. Without matchMedia (a test,
 *  an old engine) the wide layout is assumed. */
function useMedia(query: string): boolean {
  const get = () => (typeof window.matchMedia === 'function' ? window.matchMedia(query).matches : true)
  const [matches, setMatches] = useState(get)
  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return
    const list = window.matchMedia(query)
    const update = () => setMatches(list.matches)
    update()
    list.addEventListener('change', update)
    return () => list.removeEventListener('change', update)
  }, [query])
  return matches
}
