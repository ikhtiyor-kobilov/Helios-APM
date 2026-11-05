import { useCallback, useMemo, useState } from 'react'
import { GeneralBadge } from '../ui/GeneralBadge'
import type { FormEvent } from 'react'
import { useSearchParams } from 'react-router'

import {
  ApiError,
  LATENCY_LADDER_MS,
  createSLO,
  deleteSLO,
  getBurndown,
  getSLOs,
} from '../lib/api'
import type { Burndown, SLO, SLOBudget, SLOInput, SLOKind, SLOSubject } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useOptionalQueryState } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { NameSearch, useFilteredPage } from '../ui/NameSearch'
import { Pager } from '../ui/Pager'
import { useConfirm } from '../ui/Confirm'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import { Explain } from '../ui/Explain'
import { Select } from '../ui/Select'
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

/* Values only. The label and its hint are looked up at render: a module
   constant is built at import time, before a locale has been resolved. */
const KINDS: SLOKind[] = ['availability', 'latency']
const SUBJECTS: SLOSubject[] = ['service', 'transaction']

/** The objectives worth offering. Anything finer is typed into the field, but
 *  these four are what people actually promise. */
const TARGETS = [0.99, 0.995, 0.999, 0.9995]

const SLOS_PER_PAGE = 20

function blankSLO(): SLOInput {
  return {
    name: '',
    service: '',
    environment: 'production',
    subject: 'service',
    operation: '',
    kind: 'availability',
    objective: 0.999,
    window_days: 30,
    enabled: true,
    latency_threshold_ms: 300,
  }
}

export function SLOs() {
  const { t, tn } = useI18n()
  const { can } = useAuth()
  const [error, setError] = useState<string | null>(null)
  const [open, setOpen] = useState<number | null>(null)
  const [params, setParams] = useSearchParams()
  // A transaction page sends its reader here with the objective already
  // described: ?new=transaction&service=…&operation=…. The form opens filled
  // in, and the parameters are dropped once it closes so a reload does not
  // open it again.
  const prefill = useMemo<Partial<SLOInput> | null>(() => {
    if (params.get('new') !== 'transaction') return null
    const service = params.get('service') ?? ''
    const operation = params.get('operation') ?? ''
    return { subject: 'transaction', service, operation, name: operation ? `${operation} availability` : '' }
  }, [params])
  const [adding, setAdding] = useState(prefill !== null)
  const closeForm = useCallback(() => {
    setAdding(false)
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        for (const key of ['new', 'service', 'operation']) next.delete(key)
        return next
      },
      { replace: true },
    )
  }, [setParams])

  // Optional: the page is also drawn outside the shell, where nothing is selected.
  const app = useOptionalQueryState()?.app ?? ''
  const slos = useResource((signal) => getSLOs(signal, app), [app], 60_000)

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
  const { filtered, shown, page } = useFilteredPage(
    rows,
    (slo) => [slo.name, slo.service, slo.operation],
    SLOS_PER_PAGE,
  )

  const reload = useCallback(() => slos.reload(), [slos])

  return (
    <div className="slos">
      <PageHeader
        title={t('slo.title')}
        meta={
          <div className="slo-meta">
            <span>{tn('slo.count', rows.length)}</span>
            <span className={breached > 0 ? 'slo-meta-bad' : undefined}>
              {t('slo.overBudget', { count: breached })}
            </span>
            {slos.updatedAt && (
              <span className="slo-faint">
                {t('slo.asOf', { time: formatClock(slos.updatedAt) })}
              </span>
            )}
          </div>
        }
        actions={
          <>
            {rows.length > 0 && <NameSearch />}
            {can('slo:write') && (
              <button type="button" className="button button-primary" onClick={() => (adding ? closeForm() : setAdding(true))}>
                {adding ? t('incidents.cancel') : t('slo.new')}
              </button>
            )}
          </>
        }
      />

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      {adding && (
        <Panel title={t('slo.new')} subtitle={t('slo.new.subtitle')}>
          <SLOForm
            {...(prefill ? { initial: prefill } : {})}
            onSaved={() => {
              closeForm()
              reload()
            }}
            onError={setError}
          />
        </Panel>
      )}

      <Panel
        title={t('slo.list')}
        subtitle={t('slo.list.subtitle')}
      >
        {slos.loading ? (
          <Spinner label={t('slo.loading')} />
        ) : slos.error ? (
          <ErrorState error={slos.error} onRetry={slos.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title={t('slo.empty.title')}
            hint={t('slo.empty.hint')}
          />
        ) : filtered.length === 0 ? (
          <EmptyState title={t('list.filter.none')} />
        ) : (
          <>
            <ul className="slo-list">
              {shown.map((slo) => (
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
            <Pager page={page} />
          </>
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
  const t = useT()
  const confirm = useConfirm()
  const budget = slo.budget
  const remaining = budget?.remaining_fraction ?? 1
  const tone = remaining <= 0 ? 'bad' : remaining < 0.25 ? 'warn' : 'ok'

  async function remove() {
    const yes = await confirm({
      title: t('confirm.delete.title', { name: slo.name }),
      body: t('slo.delete.body'),
      confirmLabel: t('slo.delete'),
      tone: 'danger',
    })
    if (!yes) return
    try {
      await deleteSLO(slo.id)
      onError(null)
      onChanged()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : t('slo.deleteFailed'))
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
            {t('slo.over', { objective: formatObjective(t, slo), days: slo.window_days })}
          </span>
          <GeneralBadge service={slo.service} />
          <span className="slo-faint">
            {slo.service}
            {slo.environment ? ` · ${slo.environment}` : ''}
            {slo.operation ? ` · ${slo.operation}` : ''}
          </span>
          {/* A transaction objective and a service objective can carry the
              same name, the same target and completely different meanings —
              one is what a customer got, the other is one service's share of
              it. The row has to say which. */}
          {slo.subject === 'transaction' && (
            <span className="slo-faint" title={t('slo.subject.transaction.hint')}>
              {t('slo.subject.badge')}
            </span>
          )}
          {!slo.enabled && <span className="slo-faint">{t('slo.disabled')}</span>}
          {slo.origin === 'automatic' && (
            <span className="slo-faint" title={t('origin.automatic.hint')}>
              {t('origin.automatic')}
            </span>
          )}
        </div>
        <div className="slo-numbers">
          <span className="num slo-sli" title={t('slo.sli.hint')}>
            {budget ? formatPercent(budget.sli, 3) : '—'}
          </span>
          <span className="num slo-burn" title={t('slo.burn.hint')}>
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
        <span>{budget ? budgetSummary(budget, t) : t('slo.noData')}</span>
        {budget?.exhausted_in && (
          // The projection, not a forecast: it holds only while the rate does.
          <span className="slo-projection">
            {t('slo.exhaustedIn', { when: budget.exhausted_in })}
          </span>
        )}
        {canWrite && (
          <button type="button" className="button slo-delete" onClick={() => void remove()}>
            {t('slo.delete')}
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
  const t = useT()
  const width = Math.max(0, Math.min(1, remaining)) * 100
  return (
    <div
      className="slo-bar"
      role="meter"
      aria-valuenow={Math.round(remaining * 100)}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-label={t('slo.bar.label')}
    >
      <span className="slo-bar-fill" style={{ width: `${width}%` }} />
    </div>
  )
}

function BurndownPanel({ id }: { id: number }) {
  const t = useT()
  // The console's language, not the host's: an English page on a machine set
  // to Uzbek otherwise reads "1 000".
  const { locale } = useI18n()
  const burndown = useResource<Burndown>((signal) => getBurndown(id, signal), [id])

  if (burndown.loading) return <Spinner label={t('slo.burndown.loading')} />
  if (burndown.error) return <ErrorState error={burndown.error} onRetry={burndown.reload} />
  const data = burndown.data
  if (!data || data.points.length === 0) {
    return <p className="slo-faint">{t('slo.burndown.empty')}</p>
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
            label: t('slo.burndown.consumed'),
            values: consumed,
            color: 'var(--solar-500)',
            kind: 'area',
          },
        ]}
        reference={{ value: 1, label: t('slo.burndown.exhausted') }}
        format={(value) => formatPercent(value, 1)}
        label={t('slo.burndown.label', { days: data.slo.window_days })}
      />
      <p className="slo-faint">
        {t('slo.burndown.allowed', { count: Math.round(data.allowed).toLocaleString(locale) })}
      </p>
    </div>
  )
}

/* --- the form ------------------------------------------------------------- */

function SLOForm({
  initial,
  onSaved,
  onError,
}: {
  initial?: Partial<SLOInput>
  onSaved: () => void
  onError: (message: string | null) => void
}) {
  const t = useT()
  const [draft, setDraft] = useState<SLOInput>(() => ({ ...blankSLO(), ...initial }))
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
      onError(failure instanceof ApiError ? failure.message : t('slo.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
      <input
        required
        placeholder={t('slo.field.name.placeholder')}
        aria-label={t('slo.field.name')}
        value={draft.name}
        onChange={(event) => setDraft({ ...draft, name: event.target.value })}
      />
      <input
        required
        placeholder={t('slo.field.service.placeholder')}
        aria-label={t('common.service')}
        value={draft.service}
        onChange={(event) => setDraft({ ...draft, service: event.target.value })}
      />
      <input
        placeholder={t('slo.field.environment.placeholder')}
        aria-label={t('slo.field.environment')}
        value={draft.environment}
        onChange={(event) => setDraft({ ...draft, environment: event.target.value })}
      />

      {/* What the promise is about, before what it measures. Eight services at
          99.9% multiply out to 99.2% for a checkout crossing all eight, so the
          two subjects are not two ways of saying the same thing: one of them
          can be met while the thing a customer tried to do fails. */}
      <Select
        label={t('slo.field.subject')}
        value={draft.subject ?? 'service'}
        onChange={(value) =>
          setDraft({
            ...draft,
            subject: value as SLOSubject,
            // Switching back to a service objective drops the transaction
            // name: left behind it would narrow the service to one span name
            // that happens to share it.
            ...(value === 'service' ? { operation: '' } : {}),
          })
        }
        wide
        options={SUBJECTS.map((subject) => ({
          value: subject,
          label: t(`slo.subject.${subject}`),
          hint: t(`slo.subject.${subject}.hint`),
        }))}
      />

      {draft.subject === 'transaction' && (
        <input
          required
          placeholder={t('slo.field.transaction.placeholder')}
          aria-label={t('slo.field.transaction')}
          value={draft.operation ?? ''}
          onChange={(event) => setDraft({ ...draft, operation: event.target.value })}
        />
      )}
      {/* The explanation is the option's second line now rather than a dash
          and a clause inside its label: a native <option> could carry only one
          string, so "latency — the share of requests under a threshold" had to
          be one. */}
      <Select
        label={t('slo.field.kind')}
        value={draft.kind}
        onChange={(value) => setDraft({ ...draft, kind: value as SLOKind })}
        wide
        options={KINDS.map((kind) => ({
          value: kind,
          label: t(`slo.kind.${kind}`),
          hint: t(`slo.kind.${kind}.hint`),
        }))}
      />

      {draft.kind === 'latency' && (
        // A dropdown, not a number field: the counts behind these are
        // pre-aggregated, so a threshold off the ladder cannot be answered.
        <Select
          label={t('slo.field.threshold')}
          value={String(draft.latency_threshold_ms ?? 300)}
          onChange={(value) => setDraft({ ...draft, latency_threshold_ms: Number(value) })}
          options={LATENCY_LADDER_MS.map((rung) => ({
            value: String(rung),
            label: rung >= 1000 ? `${rung / 1000}s` : `${rung}ms`,
          }))}
        />
      )}

      <Select
        label={t('slo.field.objective')}
        value={String(draft.objective)}
        onChange={(value) => setDraft({ ...draft, objective: Number(value) })}
        options={TARGETS.map((target) => ({
          value: String(target),
          label: formatPercent(target, 3),
        }))}
      />
      <input
        type="number"
        aria-label={t('slo.field.windowDays')}
        placeholder={t('slo.field.windowDays.placeholder')}
        value={draft.window_days}
        onChange={(event) => setDraft({ ...draft, window_days: Number(event.target.value) })}
      />

      <button className="button button-primary" type="submit" disabled={busy}>
        {busy ? t('slo.submitting') : t('slo.submit')}
      </button>
    </form>
  )
}

/* --- formatting ----------------------------------------------------------- */

export function formatObjective(
  t: (key: string, params?: Record<string, string>) => string,
  slo: SLO,
): string {
  const target = formatPercent(slo.objective, 3)
  if (slo.kind === 'latency' && slo.latency_threshold_ms) {
    const threshold =
      slo.latency_threshold_ms >= 1000
        ? `${slo.latency_threshold_ms / 1000}s`
        : `${slo.latency_threshold_ms}ms`
    return t('slo.objective.under', { target, threshold })
  }
  return target
}

/** Trailing zeroes are dropped so 99.9% does not read as 99.900%, which invites
 *  somebody to think the extra digits mean something. */
export function formatPercent(fraction: number, decimals: number): string {
  const value = (fraction * 100).toFixed(decimals)
  return `${value.replace(/\.?0+$/, '')}%`
}

/* The budget in a sentence, in the reader's language. The API sends the same
   sentence in English for alert messages (slo.FormatBudget); a console row is
   built from the numbers beside it so it can be translated, and says the same
   thing: past the allowance, how much was spent rather than "-200% left". */
function budgetSummary(budget: SLOBudget, t: (key: string, params?: Record<string, string | number>) => string): string {
  if (budget.total === 0) return t('slo.summary.none')
  const rate = budget.current_burn_rate.toFixed(1)
  if (budget.remaining_fraction < 0) {
    return t('slo.summary.exhausted', { spent: ((1 - budget.remaining_fraction) * 100).toFixed(2), rate })
  }
  return t('slo.summary.left', { left: (budget.remaining_fraction * 100).toFixed(2), rate })
}
