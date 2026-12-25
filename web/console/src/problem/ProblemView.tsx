import { useMemo } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'

import { ErrorEvidence, FailureMessage } from '../analysis/ErrorLocation'
import { adviceText, causeText, failureHeadline, shownPlace } from '../analysis/failureText'
import { getCacheWriters, getChanges, getErrors, type KeyWrites } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { CodeBlock } from '../ui/CodeBlock'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatCount, formatRelative } from '../lib/format'
import { SourceView } from './SourceView'
import { findProblemRow, hasTrace, problemHref } from './problemLink'
import { QUIET_MS, fixOutcome } from './rank'
import './problem.css'
import { WidenRange } from '../ui/WidenRange'

/*
 * One problem, whole: what broke, where, since when and how often, why, what to
 * do, and how to tell it worked.
 *
 * All of this existed, on separate pages. An operator with one error had to
 * assemble it from the errors list, a trace, the logs and an incident's
 * playbook, and the part that says what to do was not on any page that showed the
 * error. The order here is the order of the questions.
 */

/** How much earlier another error must have started to be worth naming. Two rows
 *  that both began at the edge of the window say nothing about which came first. */
const LEAD_MS = 60 * 1000

/** Advice steps are numbered keys, and a kind of bug has as many as it needs. */
const MAX_STEPS = 6

export function ProblemView() {
  const t = useT()
  const { search } = useLocation()
  const [params] = useSearchParams()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()

  const service = params.get('service') ?? ''
  const operation = params.get('operation') ?? ''
  const type = params.get('type') ?? ''
  const message = params.get('message') ?? ''

  const loaded = useResource((signal) => getErrors({ ...resolveWindow(), limit: 100 }, signal), [range.id, env, app], refresh.ms)
  const listed = useMemo(() => loaded.data?.errors ?? [], [loaded.data])
  const address = { service, operation, type, message }
  const inList = useMemo(() => findProblemRow(listed, { service, operation, type, message }), [listed, service, operation, type, message])
  // A card opened from a trace can be a rare failure, past the hundred most
  // frequent rows of the whole window. Asked again for its service alone;
  // the whole-window list stays the first read, since only it links a symptom
  // to a cause in another service.
  const missing = Boolean(loaded.data) && !inList && Boolean(service)
  const own = useResource(
    (signal) => (missing ? getErrors({ ...resolveWindow(), service, limit: 100 }, signal) : Promise.resolve(null)),
    [missing, service, range.id, env, app],
    refresh.ms,
  )
  const all = useMemo(() => (inList ? listed : [...listed, ...(own.data?.errors ?? [])]), [inList, listed, own.data])
  const row = inList ?? findProblemRow(own.data?.errors ?? [], address)
  const earlier = useMemo(() => {
    if (!row) return []
    return all
      .filter((c) => c.service === service && c !== row && !c.caused_by && Date.parse(c.first_seen) < Date.parse(row.first_seen) - LEAD_MS)
      .sort((a, b) => Date.parse(a.first_seen) - Date.parse(b.first_seen))
      .slice(0, 3)
  }, [all, row, service])

  // The failing read is the client span's own command; a server row names it
  // through the call it failed in. The API narrows the writes to those that
  // store another type than that read needs, and with the failing line named
  // it reads that line's key and finds the lines in the code that write it.
  const read = row?.kind === 'client' ? row.operation : (row?.caused_by?.operation ?? row?.operation)
  const at: { file?: string; line?: number } = row?.file && row.line && !row.in_library ? { file: row.file, line: row.line } : {}
  const writers = useResource(
    (signal) =>
      row?.advice === 'cache_wrong_type'
        ? getCacheWriters({ ...resolveWindow(), service, version: row.service_version, read, ...at }, signal)
        : Promise.resolve({ writers: [] }),
    [row?.advice, service, row?.service_version, read, at.file, at.line, range.id, env],
    0,
  )
  const readType = writers.data?.read_type
  const code = writers.data?.code

  // Whether a later build fixed it. A caller without changes:read gets a card
  // without that one sentence, not an error.
  const deploys = useResource(
    (signal) => (service ? getChanges({ ...resolveWindow(), service, kind: 'deploy', limit: 20 }, signal).catch(() => null) : Promise.resolve(null)),
    [service, range.id, env, app],
    refresh.ms,
  )

  if ((loaded.loading && !loaded.data) || (missing && own.loading && !own.data)) {
    return (
      <Panel>
        <Spinner />
      </Panel>
    )
  }
  if (loaded.error) {
    return (
      <Panel>
        <ErrorState error={loaded.error} onRetry={loaded.reload} />
      </Panel>
    )
  }
  if (!row) {
    // The page keeps its heading when the problem has left the window, so a
    // screen reader still lands on what the page is.
    return (
      <>
        <PageHeader title={t('problem.crumb')} />
        <Panel>
          <EmptyState title={t('problem.gone')} hint={t('problem.gone.hint')} action={<WidenRange />} />
        </Panel>
      </>
    )
  }

  const advice = row.advice ?? 'unknown'
  const steps: string[] = []
  for (let n = 1; n <= MAX_STEPS; n++) {
    const step = adviceText(t, row, `fix${n}`)
    if (step) steps.push(step)
  }
  // A failure that left no message anywhere is fixed in the telemetry first:
  // the next one should arrive saying what it was.
  if (!row.message && !row.log_message && row.logs) steps.push(t(`failure.logs.fix.${row.logs}`))
  const noLine = !row.location && !row.stack
  const quiet = Date.now() - Date.parse(row.last_seen) > QUIET_MS
  const outcome = fixOutcome(row, deploys.data?.changes ?? [], Date.now())
  const cause = row.caused_by
  const causeRow = cause ? all.find((c) => c.service === cause.service && (c.type ?? '') === (cause.type ?? '') && (c.message ?? '') === (cause.message ?? '')) : undefined

  return (
    <div className="problem">
      <PageHeader
        title={failureHeadline(t, row)}
        meta={
          <>
            <Pill>{row.service}</Pill>
            <span>{row.operation}</span>
          </>
        }
      />

      {cause && (
        <div className="problem-cause" role="note">
          {/* "Start at that service" would send the reader to this same
              service when the cause is a deeper span of it; the share and
              what happened are what the traces showed. */}
          <strong>
            {cause.service === row.service
              ? t('problem.cause.same', { share: Math.round(cause.share * 100) })
              : t('problem.cause.in', { share: Math.round(cause.share * 100), service: cause.service })}
          </strong>
          <code>{causeText(cause)}</code>
          {causeRow && <Link to={problemHref(causeRow, search)}>{t('problem.symptom.open')}</Link>}
        </div>
      )}

      <dl className="problem-facts">
        <div>
          <dt>{t('problem.count')}</dt>
          <dd className="num">{formatCount(row.occurrences)}</dd>
        </div>
        <div>
          <dt>{t('problem.since')}</dt>
          <dd>{formatRelative(row.first_seen)}</dd>
        </div>
        <div>
          <dt>{t('problem.last')}</dt>
          <dd>{formatRelative(row.last_seen)}</dd>
        </div>
        <div>
          <dt>{t('problem.state')}</dt>
          <dd className={quiet ? 'problem-quiet' : 'problem-live'}>{quiet ? t('problem.state.quiet', { ago: formatRelative(row.last_seen) }) : t('problem.state.live')}</dd>
        </div>
      </dl>

      <Panel title={t('problem.what')}>
        {/* The error as the service recorded it, word for word: the type
            it threw, then its message or the line its request logged. */}
        <p className="problem-type">
          <code>{row.type || row.operation}</code>
        </p>
        <FailureMessage failure={row} className="problem-message" />
        <ErrorEvidence failure={row} />
      </Panel>

      <Panel title={t('problem.where')}>
        <ul className="problem-where">
          <li>
            <span>{t('common.service')}</span>
            <Link to={{ pathname: `/services/${encodeURIComponent(row.service)}`, search }}>{row.service}</Link>
          </li>
          <li>
            {/* A logged error has no endpoint: the logger that wrote it. */}
            <span>{t(row.source === 'log' ? 'problem.logger' : 'problem.endpoint')}</span>
            <code>{row.operation}</code>
            {row.also_on && row.also_on.length > 0 && <em>{t('problem.alsoOn', { names: row.also_on.join(', ') })}</em>}
          </li>
          {row.target && (
            <li>
              <span>{t('problem.target')}</span>
              <code>{row.target}</code>
            </li>
          )}
          {row.location && (
            <li>
              <span>{t('problem.line')}</span>
              {/* A runtime's or a library's own frame: its file and line say
                  where, the internal function name after it says nothing to
                  the reader and stays in the stack below. */}
              <code>{shownPlace(row.location, row.in_library)}</code>
              {row.in_library && <em>{t('problem.inLibrary')}</em>}
            </li>
          )}
          {noLine && (
            <li>
              <span>{t('problem.line')}</span>
              <em>{t('problem.line.none')}</em>
            </li>
          )}
        </ul>
        <div className="problem-links">
          {hasTrace(row) && <Link to={{ pathname: `/traces/${row.sample_trace}`, search }}>{t('problem.open.trace')}</Link>}
          <Link to={{ pathname: '/logs', search: withParams(search, { service: row.service, level: 'error' }) }}>{t('problem.open.logs')}</Link>
        </div>
      </Panel>

      {row.file && row.line ? (
        <Panel title={t('problem.code')} subtitle={t('problem.code.hint')} flush>
          <SourceView service={row.service} version={row.service_version} file={row.file} line={row.line} />
        </Panel>
      ) : null}

      {row.stack && (
        <Panel title={t('errors.stack')}>
          <details className="problem-stack">
            <summary>{t('problem.stack.open')}</summary>
            <CodeBlock text={row.stack} lang="log" />
          </details>
        </Panel>
      )}

      <Panel title={t('problem.why')}>
        <p>{adviceText(t, row, 'why')}</p>

        {advice === 'cache_wrong_type' && code && readType && <CodeWrites code={code} type={readType} />}
        {advice === 'cache_wrong_type' && readType && (writers.data?.writers?.length ?? 0) === 0 && !writers.loading && (
          <p className="problem-note">{t('problem.writers.none', { read: read ?? '', type: readType })}</p>
        )}
        {advice === 'cache_wrong_type' && (writers.data?.writers?.length ?? 0) > 0 && (
          <div className="problem-evidence">
            <h4>{readType ? t('problem.writers.typed', { read: read ?? '' }) : t('problem.writers')}</h4>
            <p className="problem-note">
              {readType ? t('problem.writers.typedNote', { read: read ?? '', type: readType }) : t('problem.writers.note', { read: read ?? '' })}
            </p>
            <ul>
              {writers.data?.writers.map((writer) => (
                <li key={`${writer.command}|${writer.operation}`}>
                  <code>{writer.command}</code> <span className="answer-faint">{writer.type}</span> <span>{writer.operation}</span> <span className="num">{formatCount(writer.calls)}</span>
                </li>
              ))}
            </ul>
          </div>
        )}

        {earlier.length > 0 && (
          <div className="problem-evidence">
            <h4>{t('problem.earlier')}</h4>
            <p className="problem-note">{t('problem.earlier.note')}</p>
            <ul>
              {earlier.map((other) => (
                <li key={`${other.operation}|${other.type}|${other.message}`}>
                  <Link to={problemHref(other, search)}>{other.type || other.operation}</Link> <span>{other.location}</span>{' '}
                  <span>{formatRelative(other.first_seen)}</span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </Panel>

      <Panel title={t('problem.fix')}>
        <ol className="problem-steps">
          {steps.map((step) => (
            <li key={step}>{step}</li>
          ))}
        </ol>
      </Panel>

      <Panel title={t('problem.verify')}>
        {outcome && (
          <p className={`problem-outcome problem-outcome-${outcome.state}`} role="status">
            {t(`problem.outcome.${outcome.state}`, {
              version: outcome.deploy.version ?? '',
              when: formatRelative(outcome.deploy.occurred_at),
            })}
            {outcome.deploy.verdict && ` ${t('problem.outcome.verdict', { verdict: t(`releases.verdict.${outcome.deploy.verdict.verdict}`) })}`}
          </p>
        )}
        <p>{adviceText(t, row, 'verify')}</p>
        <p className="problem-note">{t('problem.verify.note')}</p>
      </Panel>
    </div>
  )
}

function withParams(search: string, extra: Record<string, string>): string {
  const next = new URLSearchParams(search)
  next.delete('w')
  for (const [key, value] of Object.entries(extra)) next.set(key, value)
  return `?${next.toString()}`
}


/*
 * The lines in the service's code that write the failing read's key as another
 * type, read from the code connected with SIRIUS_SOURCE_MAP. With no code
 * connected the code panel above already says how to connect it.
 */
function CodeWrites({ code, type }: { code: KeyWrites; type: string }) {
  const t = useT()
  const key = code.key ?? ''
  const writes = code.writes ?? []
  if (code.reason === 'no_key') return <p className="problem-note">{t('problem.code.writes.noKey')}</p>
  if (code.reason) return null
  if (writes.length === 0) return <p className="problem-note">{t('problem.code.writes.none', { key, type, files: code.files })}</p>
  return (
    <div className="problem-evidence">
      <h4>{t('problem.code.writes', { key })}</h4>
      <p className="problem-note">
        {t('problem.code.writes.note', { key, type, files: code.files })}
        {code.partial && ` ${t('problem.code.writes.partial')}`}
      </p>
      <ul>
        {writes.map((write) => (
          <li key={`${write.path}:${write.line}`} className="problem-code-write">
            <code>
              {write.path}:{write.line}
            </code>{' '}
            <span className="answer-faint">{write.command}</span>
            <code className="problem-code-text">{write.text}</code>
          </li>
        ))}
      </ul>
    </div>
  )
}
