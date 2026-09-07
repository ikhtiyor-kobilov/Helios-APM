import { useCallback, useMemo, useState } from 'react'
import type { FormEvent } from 'react'

import {
  ApiError,
  LATENCY_LADDER_MS,
  createSLO,
  deleteSLO,
  getBurndown,
  getSLOs,
} from '../lib/api'
import type { Burndown, SLO, SLOInput, SLOKind } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import { Explain } from '../ui/Explain'
import { formatClock } from '../lib/format'
import './admin/admin.css'
import './slos.css'

/*
 * The promises, and what is left of each.
 *
 * The list is ranked by budget remaining rather than by name, because the only
 * question this page answers during an incident is "which promise is closest to
 * being broken". A name is how you find one afterwards.
 *
 * Every row carries its budget from the list endpoint, so ranking costs no
 * request per row. The burndown is fetched only for the objective somebody
 * opens.
 */

const KINDS: { value: SLOKind; label: string; hint: string }[] = [
  { value: 'availability', label: 'Availability', hint: 'a request that did not fail' },
  { value: 'latency', label: 'Latency', hint: 'and finished inside the threshold' },
]

/** The objectives worth offering. Anything finer is typed into the field, but
 *  these four are what people actually promise. */
const TARGETS = [0.99, 0.995, 0.999, 0.9995]

function blankSLO(): SLOInput {
  return {
    name: '',
    service: '',
    environment: 'production',
    kind: 'availability',
    objective: 0.999,
    window_days: 30,
    enabled: true,
    latency_threshold_ms: 300,
  }
}

export function SLOs() {
  const { can } = useAuth()
  const [error, setError] = useState<string | null>(null)
  const [open, setOpen] = useState<number | null>(null)
  const [adding, setAdding] = useState(false)

  const slos = useResource((signal) => getSLOs(signal), [], 60_000)

  const rows = useMemo(() => {
    const list = [...(slos.data?.slos ?? [])]
    // Worst budget first, then the ones with no traffic, then by name. An
    // objective with nothing left is the one somebody has to decide about.
    list.sort((a, b) => {
      const left = a.budget?.remaining_fraction ?? 1
      const right = b.budget?.remaining_fraction ?? 1
      return left - right || a.name.localeCompare(b.name)
    })
    return list
  }, [slos.data])

  const breached = rows.filter((slo) => (slo.budget?.remaining_fraction ?? 1) <= 0).length

  const reload = useCallback(() => slos.reload(), [slos])

  return (
    <div className="slos">
      <PageHeader
        title="Service level objectives"
        meta={
          <div className="slo-meta">
            <span>{rows.length} objectives</span>
            <span className={breached > 0 ? 'slo-meta-bad' : undefined}>{breached} over budget</span>
            {slos.updatedAt && <span className="slo-faint">as of {formatClock(slos.updatedAt)}</span>}
          </div>
        }
        actions={
          can('slo:write') && (
            <button type="button" className="button button-primary" onClick={() => setAdding((on) => !on)}>
              {adding ? 'Cancel' : 'New objective'}
            </button>
          )
        }
      />

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {adding && (
        <Panel title="New objective" subtitle="A promise about one service, measured over a rolling window.">
          <SLOForm
            onSaved={() => {
              setAdding(false)
              reload()
            }}
            onError={setError}
          />
        </Panel>
      )}

      <Panel
        title="Objectives"
        subtitle="Ranked by what is left of the budget, because that is the question an incident asks."
      >
        {slos.loading ? (
          <Spinner label="Reading objectives" />
        ) : slos.error ? (
          <ErrorState error={slos.error} onRetry={slos.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title="No objectives yet"
            hint="An SLO turns 'checkout feels slow' into a number somebody can decide on."
          />
        ) : (
          <ul className="slo-list">
            {rows.map((slo) => (
              <SLORow
                key={slo.id}
                slo={slo}
                open={open === slo.id}
                canWrite={can('slo:write')}
                onToggle={() => setOpen(open === slo.id ? null : slo.id)}
                onChanged={reload}
                onError={setError}
              />
            ))}
          </ul>
        )}
      </Panel>
    </div>
  )
}

/* --- one objective -------------------------------------------------------- */

function SLORow({
  slo,
  open,
  canWrite,
  onToggle,
  onChanged,
  onError,
}: {
  slo: SLO
  open: boolean
  canWrite: boolean
  onToggle: () => void
  onChanged: () => void
  onError: (message: string | null) => void
}) {
  const budget = slo.budget
  const remaining = budget?.remaining_fraction ?? 1
  const tone = remaining <= 0 ? 'bad' : remaining < 0.25 ? 'warn' : 'ok'

  async function remove() {
    try {
      await deleteSLO(slo.id)
      onError(null)
      onChanged()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : 'The objective could not be deleted.')
    }
  }

  return (
    <li className={`slo-card slo-${tone}`}>
      <div className="slo-head">
        <div className="slo-identity">
          <button type="button" className="slo-name" onClick={onToggle} aria-expanded={open}>
            {slo.name}
          </button>
          <span className="slo-target">
            {formatObjective(slo)} over {slo.window_days}d
          </span>
          <span className="slo-faint">
            {slo.service}
            {slo.environment ? ` · ${slo.environment}` : ''}
            {slo.operation ? ` · ${slo.operation}` : ''}
          </span>
          {!slo.enabled && <span className="slo-faint">disabled</span>}
        </div>
        <div className="slo-numbers">
          <span className="num slo-sli" title="Service level indicator over the window">
            {budget ? formatPercent(budget.sli, 3) : '—'}
          </span>
          <span className="num slo-burn" title="Burn rate over the last hour">
            {budget ? `${budget.current_burn_rate.toFixed(1)}x` : '—'}
          </span>
          {/* The explainer sits on the burn rate rather than in a legend: it
              is the number on this page a newcomer misreads, and 14x means
              nothing until somebody says what it burns through. */}
          <Explain term="burnRate" />
        </div>
      </div>

      <BudgetBar remaining={remaining} />

      <div className="slo-sub">
        <span>{budget?.summary ?? 'no data yet'}</span>
        {budget?.exhausted_in && (
          // The projection, not a forecast: it holds only while the rate does.
          <span className="slo-projection">budget gone in {budget.exhausted_in} at this rate</span>
        )}
        {canWrite && (
          <button type="button" className="button slo-delete" onClick={() => void remove()}>
            Delete
          </button>
        )}
      </div>

      {open && <BurndownPanel id={slo.id} />}
    </li>
  )
}

/** The bar is the budget, not the SLI: 99.2% against a 99% objective looks
 *  healthy as a percentage and is 20% of the way through the month's allowance,
 *  which is the number that decides anything. */
function BudgetBar({ remaining }: { remaining: number }) {
  const width = Math.max(0, Math.min(1, remaining)) * 100
  return (
    <div
      className="slo-bar"
      role="meter"
      aria-valuenow={Math.round(remaining * 100)}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-label="Error budget remaining"
    >
      <span className="slo-bar-fill" style={{ width: `${width}%` }} />
    </div>
  )
}

function BurndownPanel({ id }: { id: number }) {
  const burndown = useResource<Burndown>((signal) => getBurndown(id, signal), [id])

  if (burndown.loading) return <Spinner label="Reading the burndown" />
  if (burndown.error) return <ErrorState error={burndown.error} onRetry={burndown.reload} />
  const data = burndown.data
  if (!data || data.points.length === 0) {
    return <p className="slo-faint">No traffic in this window, so nothing has been spent.</p>
  }

  // Plotted as the budget consumed rather than as what is left, because a
  // chart's scale runs upwards: overspend is then a line above the reference
  // instead of a value the axis cannot show.
  const consumed = data.points.map((point) => 1 - point.remaining_fraction)

  return (
    <div className="slo-burndown">
      <TimeSeriesChart
        timestamps={data.points.map((point) => point.timestamp)}
        series={[
          {
            id: 'consumed',
            label: 'Budget consumed',
            values: consumed,
            color: 'var(--solar-500)',
            kind: 'area',
          },
        ]}
        reference={{ value: 1, label: 'budget exhausted' }}
        format={(value) => formatPercent(value, 1)}
        label={`Error budget consumed over ${data.slo.window_days} days`}
      />
      <p className="slo-faint">
        {Math.round(data.allowed).toLocaleString()} bad requests are allowed over this window.
      </p>
    </div>
  )
}

/* --- the form ------------------------------------------------------------- */

function SLOForm({
  onSaved,
  onError,
}: {
  onSaved: () => void
  onError: (message: string | null) => void
}) {
  const [draft, setDraft] = useState<SLOInput>(blankSLO)
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await createSLO({
        ...draft,
        // An availability objective has no threshold, and sending one would
        // put a number in the row that nothing reads.
        ...(draft.kind === 'availability' ? { latency_threshold_ms: 0 } : {}),
      })
      onError(null)
      onSaved()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : 'The objective could not be saved.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
      <input
        required
        placeholder="name"
        aria-label="Objective name"
        value={draft.name}
        onChange={(event) => setDraft({ ...draft, name: event.target.value })}
      />
      <input
        required
        placeholder="service"
        aria-label="Service"
        value={draft.service}
        onChange={(event) => setDraft({ ...draft, service: event.target.value })}
      />
      <input
        placeholder="environment"
        aria-label="Environment"
        value={draft.environment}
        onChange={(event) => setDraft({ ...draft, environment: event.target.value })}
      />
      <select
        aria-label="SLI kind"
        value={draft.kind}
        onChange={(event) => setDraft({ ...draft, kind: event.target.value as SLOKind })}
      >
        {KINDS.map((kind) => (
          <option key={kind.value} value={kind.value}>
            {kind.label} — {kind.hint}
          </option>
        ))}
      </select>

      {draft.kind === 'latency' && (
        // A dropdown, not a number field: the counts behind these are
        // pre-aggregated, so a threshold off the ladder cannot be answered.
        <select
          aria-label="Latency threshold"
          value={draft.latency_threshold_ms ?? 300}
          onChange={(event) => setDraft({ ...draft, latency_threshold_ms: Number(event.target.value) })}
        >
          {LATENCY_LADDER_MS.map((rung) => (
            <option key={rung} value={rung}>
              {rung >= 1000 ? `${rung / 1000}s` : `${rung}ms`}
            </option>
          ))}
        </select>
      )}

      <select
        aria-label="Objective"
        value={draft.objective}
        onChange={(event) => setDraft({ ...draft, objective: Number(event.target.value) })}
      >
        {TARGETS.map((target) => (
          <option key={target} value={target}>
            {formatPercent(target, 3)}
          </option>
        ))}
      </select>
      <input
        type="number"
        aria-label="Window days"
        placeholder="window (days)"
        value={draft.window_days}
        onChange={(event) => setDraft({ ...draft, window_days: Number(event.target.value) })}
      />

      <button className="button button-primary" type="submit" disabled={busy}>
        {busy ? 'Saving…' : 'Add objective'}
      </button>
    </form>
  )
}

/* --- formatting ----------------------------------------------------------- */

export function formatObjective(slo: SLO): string {
  const target = formatPercent(slo.objective, 3)
  if (slo.kind === 'latency' && slo.latency_threshold_ms) {
    const threshold =
      slo.latency_threshold_ms >= 1000
        ? `${slo.latency_threshold_ms / 1000}s`
        : `${slo.latency_threshold_ms}ms`
    return `${target} under ${threshold}`
  }
  return target
}

/** Trailing zeroes are dropped so 99.9% does not read as 99.900%, which invites
 *  somebody to think the extra digits mean something. */
export function formatPercent(fraction: number, decimals: number): string {
  const value = (fraction * 100).toFixed(decimals)
  return `${value.replace(/\.?0+$/, '')}%`
}
