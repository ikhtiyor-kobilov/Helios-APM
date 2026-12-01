import { useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

import { getLogRootCause } from '../lib/api'
import type { LogLine, LogRootCause as RootCause, OriginSpan, StackFrame } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { Sparkline } from '../charts/Sparkline'
import { fillLogVolume } from '../charts/buckets'
import { ErrorState, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatCount, formatDurationNs, formatRelative } from '../lib/format'
import { lineKey } from './selection'
import { Highlighted } from '../ui/CodeBlock'
import { CopyButton } from '../ui/CopyButton'

/*
 * Where one line's failure started.
 *
 * The answer is a sentence first and the evidence after it, in the order a
 * person checks: the call that failed first, the line of code it failed on,
 * when this shape of line began, what changed just before, and who else was
 * failing at the time. Every section says why it is empty rather than
 * disappearing, because "no trace on this line" is itself the next step.
 */

export function LogRootCause({ line, onClose }: { line: LogLine; onClose: () => void }) {
  const t = useT()
  const result = useResource<RootCause>((signal) => getLogRootCause(line, signal), [lineKey(line)])

  return (
    <section className="lrc" aria-label={t('logs.rc.title')}>
      <header className="lrc-head">
        <div>
          <h3 className="lrc-title">{t('logs.rc.title')}</h3>
          <p className="lrc-subject">
            <span className={`log-badge log-level-${line.level}`}>{line.level}</span> {line.service} ·{' '}
            {formatClock(line.timestamp)} — <span className="lrc-body">{clipText(line.body, 160)}</span>
          </p>
        </div>
        <button type="button" className="button" onClick={onClose}>
          {t('logs.rc.close')}
        </button>
      </header>

      {result.error ? (
        <ErrorState error={result.error} onRetry={result.reload} />
      ) : result.loading || !result.data ? (
        <Spinner label={t('logs.rc.loading')} />
      ) : (
        <RootCauseBody data={result.data} line={line} />
      )}
    </section>
  )
}

function RootCauseBody({ data, line }: { data: RootCause; line: LogLine }) {
  const t = useT()
  const say = useSay()
  const missing = data.missing ?? {}
  const verdict = data.verdict

  return (
    <div className="lrc-grid">
      <div className={`lrc-verdict lrc-verdict-${verdict.kind}`}>
        <div className="lrc-verdict-head">
          <strong>{verdictTitle(t, data)}</strong>
          <Pill title={t('logs.rc.confidence.hint')}>{t(`logs.rc.confidence.${verdict.confidence}`)}</Pill>
        </div>
        {/* A network code in words first, the error as recorded after it. */}
        {verdict.plain && <p className="lrc-plain">{say(verdict.plain)}</p>}
        {verdict.message && <code className="lrc-message">{clipText(verdict.message, 400)}</code>}
        <p className="lrc-advice">{t(`logs.rc.advice.${verdict.kind}`)}</p>
      </div>

      <Section title={t('logs.rc.chain')} empty={missing.trace ?? missing.origin}>
        {data.chain && data.chain.length > 0 && (
          <>
            <ol className="lrc-chain">
              {data.chain.map((span, i) => (
                <ChainStep key={span.span_id} span={span} origin={i === data.chain!.length - 1} />
              ))}
            </ol>
            {line.trace_id && (
              <Link className="lrc-link" to={`/traces/${line.trace_id}`}>
                {t('logs.rc.openTrace')}
              </Link>
            )}
          </>
        )}
      </Section>

      <Section title={t('logs.rc.code')} empty={data.code ? undefined : missing.code}>
        {data.code && <CodeBlock data={data} />}
      </Section>

      <Section title={t('logs.rc.pattern')} empty={data.pattern ? undefined : t('logs.rc.pattern.none')}>
        {data.pattern && (
          <div className="lrc-pattern">
            <div className="lrc-pattern-facts">
              {data.pattern.is_new ? (
                <Pill title={t('logs.rc.pattern.new.hint')}>{t('logs.rc.pattern.new')}</Pill>
              ) : (
                <Pill>{t('logs.rc.pattern.old')}</Pill>
              )}
              {data.pattern.first_seen && (
                <span>
                  {t('logs.rc.pattern.first', {
                    when: formatClock(data.pattern.first_seen),
                    ago: formatRelative(data.pattern.first_seen),
                  })}
                </span>
              )}
              <span>{t('logs.rc.pattern.total', { count: formatCount(data.pattern.total) })}</span>
            </div>
            <Sparkline
              values={fillLogVolume({
                range: data.pattern.range,
                step_seconds: data.pattern.step_seconds,
                points: data.pattern.points,
              }).map((p) => p.total)}
              label={t('logs.rc.pattern.chart')}
              color="var(--error)"
              width={260}
              height={36}
            />
          </div>
        )}
      </Section>

      <Section
        title={t('logs.rc.changes')}
        empty={
          data.changes && data.changes.length > 0 ? undefined : (missing.changes ?? t('logs.rc.changes.none'))
        }
      >
        <ul className="lrc-list">
          {(data.changes ?? []).map((change) => (
            <li key={change.id}>
              <Pill>{t(`changes.kind.${change.kind}`)}</Pill> <strong>{change.service}</strong>
              {change.version && <span className="num"> {change.version}</span>}
              {change.title && <span> — {change.title}</span>}
              <span className="lrc-muted">
                {' '}
                · {formatClock(change.occurred_at)} ({formatRelative(change.occurred_at)})
              </span>
            </li>
          ))}
        </ul>
        {(data.changes ?? []).length > 0 && (
          <Link className="lrc-link" to={`/changes?service=${encodeURIComponent(line.service)}`}>
            {t('logs.rc.openChanges')}
          </Link>
        )}
      </Section>

      <Section
        title={t('logs.rc.neighbours')}
        empty={data.neighbours && data.neighbours.length > 0 ? undefined : t('logs.rc.neighbours.none')}
      >
        <ul className="lrc-list">
          {(data.neighbours ?? []).map((n) => (
            <li key={n.service}>
              <Link to={`/logs?service=${encodeURIComponent(n.service)}&level=error`}>
                <strong>{n.service}</strong>
              </Link>{' '}
              <Pill>{n.before ? t('logs.rc.neighbours.before') : t('logs.rc.neighbours.after')}</Pill>{' '}
              <span className="lrc-muted">
                {t('logs.rc.neighbours.count', { count: formatCount(n.count) })} · {formatClock(n.first)}
              </span>
              <code className="lrc-sample">{clipText(n.sample, 200)}</code>
            </li>
          ))}
        </ul>
      </Section>

      {data.trace_errors && data.trace_errors.length > 0 && (
        <Section title={t('logs.rc.traceLines')}>
          <ol className="lrc-list lrc-trace-lines">
            {data.trace_errors.map((other) => (
              <li key={lineKey(other)} className={lineKey(other) === lineKey(line) ? 'lrc-current' : undefined}>
                <span className="lrc-muted">{formatClock(other.timestamp)}</span>{' '}
                <span className={`log-badge log-level-${other.level}`}>{other.level}</span>{' '}
                <strong>{other.service}</strong> {clipText(other.body, 240)}
              </li>
            ))}
          </ol>
        </Section>
      )}
    </div>
  )
}

function verdictTitle(t: ReturnType<typeof useT>, data: RootCause): string {
  const v = data.verdict
  switch (v.kind) {
    case 'span':
      return t('logs.rc.verdict.span', { service: v.service, operation: v.operation ?? '' })
    case 'frame':
      return t('logs.rc.verdict.frame', { location: v.message ?? '' })
    case 'change':
      return t('logs.rc.verdict.change', { change: v.message ?? v.service })
    case 'neighbour':
      return t('logs.rc.verdict.neighbour', { service: v.service })
    default:
      return t('logs.rc.verdict.unknown')
  }
}

function ChainStep({ span, origin }: { span: OriginSpan; origin: boolean }) {
  const t = useT()
  const detail = span.exception || span.status_message || (span.http_status_code ? `HTTP ${span.http_status_code}` : '')
  return (
    <li className={origin ? 'lrc-step lrc-step-origin' : 'lrc-step'}>
      <div className="lrc-step-head">
        <strong>{span.service}</strong> <span className="lrc-op">{span.operation}</span>
        <span className="lrc-muted"> · {formatDurationNs(span.duration_ns)}</span>
        {origin && <Pill title={t('logs.rc.origin.hint')}>{t('logs.rc.origin')}</Pill>}
      </div>
      {detail && <code className="lrc-message">{clipText(detail, 300)}</code>}
      {origin && span.db_statement && (
        <span className="db-statement-text">
          <code className="lrc-message">
            <Highlighted text={clipText(span.db_statement, 300)} lang="sql" />
          </code>
          <CopyButton text={span.db_statement} className="db-statement-copy" />
        </span>
      )}
      {origin && span.peer_service && (
        <span className="lrc-muted">{t('logs.rc.peer', { peer: span.peer_service })}</span>
      )}
    </li>
  )
}

function CodeBlock({ data }: { data: RootCause }) {
  const t = useT()
  const [all, setAll] = useState(false)
  const pointer = data.code!
  const frames = data.frames ?? []
  const shown = all ? frames : frames.slice(0, 6)
  return (
    <div className="lrc-code">
      <p className="lrc-culprit">
        <code>
          {pointer.file}
          {pointer.line ? `:${pointer.line}` : ''}
        </code>
        {pointer.function && <span className="lrc-muted"> — {pointer.function}</span>}
      </p>
      {frames.length > 0 && (
        <>
          <ol className="lrc-frames">
            {shown.map((frame, i) => (
              <FrameRow key={`${frame.file}:${frame.line}:${i}`} frame={frame} />
            ))}
          </ol>
          {frames.length > 6 && (
            <button type="button" className="log-pattern-link" onClick={() => setAll((v) => !v)}>
              {all ? t('logs.rc.frames.less') : t('logs.rc.frames.more', { count: frames.length })}
            </button>
          )}
        </>
      )}
    </div>
  )
}

function FrameRow({ frame }: { frame: StackFrame }) {
  return (
    <li className={frame.app ? 'lrc-frame lrc-frame-app' : 'lrc-frame'}>
      {frame.function && <span>{frame.function} </span>}
      <span className="lrc-muted">
        {frame.file}
        {frame.line ? `:${frame.line}` : ''}
      </span>
    </li>
  )
}

function Section({ title, empty, children }: { title: string; empty?: string; children?: ReactNode }) {
  return (
    <div className="lrc-section">
      <h4 className="lrc-section-title">{title}</h4>
      {empty ? <p className="lrc-muted">{empty}</p> : children}
    </div>
  )
}

function clipText(text: string, max: number): string {
  return text.length > max ? `${text.slice(0, max)}…` : text
}
