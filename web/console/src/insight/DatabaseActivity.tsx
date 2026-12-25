import { ApiError, getDatabaseActivity } from '../lib/api'
import type { DBQuery, WaitState } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { ErrorState, Spinner } from '../ui/primitives'
import './databaseActivity.css'
import { Highlighted } from '../ui/CodeBlock'
import { CopyButton } from '../ui/CopyButton'

/*
 * A database's own account of itself, beside its callers' account of it.
 *
 * The panel above this is what the services saw: how long their calls took.
 * This is what the database did with them — where its active sessions spent
 * their time (a lock, the disk, the CPU) and which statements cost it the
 * most, with the plan it chose for each. "Checkout is slow because orders-db
 * is slow" is where the callers' view stops; "because UPDATE orders waits on
 * a row lock" is where this one does.
 *
 * Both come from the PostgreSQL receiver's events, which are off by default
 * there; a database that sends none gets the two settings that turn them on
 * rather than an empty panel. A reader who may not see the database's
 * activity (another team's statements are in it) gets nothing at all.
 */

const WAIT_COLORS: Record<string, string> = {
  CPU: 'var(--ok)',
  Lock: 'var(--crit)',
  LWLock: 'var(--warn)',
  IO: 'var(--secondary-500)',
  Timeout: 'var(--idle)',
}

const waitName = (w: Pick<WaitState, 'type' | 'event'>) => (w.event ? `${w.type} · ${w.event}` : w.type)

export function DatabaseActivity({ name, refreshMs = 0 }: { name: string; refreshMs?: number }) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const loaded = useResource((signal) => getDatabaseActivity(name, resolveWindow(), signal), [name, resolveWindow], refreshMs)

  if (loaded.error instanceof ApiError && loaded.error.status === 404) return null
  if (loaded.error) return <ErrorState error={loaded.error} onRetry={loaded.reload} />
  const activity = loaded.data
  if (!activity) return <Spinner label={t('dbact.loading')} />

  if (!activity.collected) {
    return (
      <>
        <h3 className="backends-heading">{t('dbact.waits.title')}</h3>
        <p className="backends-since">{t('dbact.off')}</p>
      </>
    )
  }

  return (
    <>
      <h3 className="backends-heading">{t('dbact.waits.title')}</h3>
      {activity.wait_states.length === 0 ? (
        <p className="backends-since">{t('dbact.waits.none')}</p>
      ) : (
        <>
          <div className="dbact-bar" aria-hidden="true">
            {activity.wait_states.map((w) => (
              <i key={waitName(w)} style={{ flexGrow: w.samples, background: WAIT_COLORS[w.type] ?? 'var(--fg-faint)' }} />
            ))}
          </div>
          <ul className="dbact-waits" aria-label={t('dbact.waits.label')}>
            {activity.wait_states.map((w) => (
              <li key={waitName(w)}>
                <span className="dbact-swatch" style={{ background: WAIT_COLORS[w.type] ?? 'var(--fg-faint)' }} aria-hidden="true" />
                <span>{waitName(w)}</span>
                <span className="num">{formatPercent(w.share)}</span>
              </li>
            ))}
          </ul>
          <p className="backends-since">{t('dbact.waits.hint', { samples: formatCount(activity.samples) })}</p>
        </>
      )}

      <h3 className="backends-heading">{t('dbact.queries.title')}</h3>
      <p className="backends-since">{t('dbact.queries.hint')}</p>
      {activity.queries.length === 0 ? (
        <p className="backends-since">{t('dbact.queries.none')}</p>
      ) : (
        <ol className="backends-statements">
          {activity.queries.map((q) => (
            <TopQuery key={q.query_id} query={q} />
          ))}
        </ol>
      )}
    </>
  )
}

function TopQuery({ query }: { query: DBQuery }) {
  const t = useT()
  const lines = query.plan ? planLines(query.plan) : []
  return (
    <li className="backends-statement dbact-query">
      <span className="db-statement-text">
        <code title={query.query}>
          <Highlighted text={query.query} lang="sql" />
        </code>
        <CopyButton text={query.query} className="db-statement-copy" />
      </span>
      <span className="backends-statement-numbers">
        <span className="num">{formatDurationNs(query.total_ms * 1e6)}</span>
        <span className="num backends-faint">
          {t('backends.statement.each', { count: formatCount(query.calls), avg: formatDurationNs(query.mean_ms * 1e6) })}
        </span>
        {query.wait && <span className="dbact-wait">{t('dbact.waitsOn', { wait: waitName(query.wait) })}</span>}
      </span>
      {lines.length > 0 && (
        <details className="dbact-plan">
          <summary>{t('dbact.plan')}</summary>
          <ol>
            {lines.map((line, i) => (
              <li key={i} className={line.seq ? 'is-seq' : undefined} style={{ paddingInlineStart: `${line.depth * 1.1}rem` }}>
                <span>{line.text}</span>
                <span className="num backends-faint">{t('dbact.plan.cost', { cost: line.cost, rows: formatCount(line.rows) })}</span>
              </li>
            ))}
          </ol>
        </details>
      )}
    </li>
  )
}

interface PlanNode {
  'Node Type'?: string
  'Relation Name'?: string
  'Index Name'?: string
  'Total Cost'?: number
  'Plan Rows'?: number
  Plans?: PlanNode[]
}

export interface PlanLine {
  depth: number
  text: string
  cost: number
  rows: number
  /** A sequential scan: the line a slow plan is usually explained by. */
  seq: boolean
}

/** EXPLAIN (FORMAT JSON) as indented lines, the way `EXPLAIN` prints it. */
export function planLines(plan: string): PlanLine[] {
  let root: PlanNode | undefined
  try {
    const parsed = JSON.parse(plan) as { Plan?: PlanNode }[]
    root = Array.isArray(parsed) ? parsed[0]?.Plan : undefined
  } catch {
    return []
  }
  const out: PlanLine[] = []
  const walk = (node: PlanNode, depth: number) => {
    const type = node['Node Type'] ?? '?'
    let text = type
    if (node['Index Name']) text += ` using ${node['Index Name']}`
    if (node['Relation Name']) text += ` on ${node['Relation Name']}`
    out.push({ depth, text, cost: node['Total Cost'] ?? 0, rows: node['Plan Rows'] ?? 0, seq: type === 'Seq Scan' })
    for (const child of node.Plans ?? []) walk(child, depth + 1)
  }
  if (root) walk(root, 0)
  return out
}
