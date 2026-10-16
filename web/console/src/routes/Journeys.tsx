import { useState } from 'react'
import type { FormEvent } from 'react'
import { useSearchParams } from 'react-router'

import { ApiError, createJourney, deleteJourney, getJourneyFunnel, getJourneys, getTransactions } from '../lib/api'
import type { Funnel, Journey, JourneyStep } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatPercent } from '../lib/format'
import { SelectField } from '../ui/Field'
import { useConfirm } from '../ui/Confirm'
import { useToast } from '../ui/Toast'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import './journeys.css'

/*
 * Business journeys: transactions a customer goes through in order, read as a
 * funnel.
 *
 * A transaction page answers "did checkout work". This one answers "of the
 * people who put something in the cart, how many paid" — the question asked
 * when every transaction is green and the money still does not arrive. Each
 * bar is the users who did that step after every earlier one, inside the
 * journey's window, and the drop between two bars is where they left. The
 * largest drop is marked: it is the step to open first.
 *
 * The user comes from the entry spans' attributes. A journey whose spans name
 * nobody would read as a funnel nobody walked through, so the page says the
 * spans carry no user instead of drawing zeros as a fact about customers.
 *
 * The journey being read is in the URL (`journey=`), beside the window, so a
 * funnel pasted into a channel opens on the same funnel.
 */

const WINDOWS = [15, 30, 60, 240, 1440] as const

export function Journeys() {
  const t = useT()
  const { can } = useAuth()
  const confirm = useConfirm()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [creating, setCreating] = useState(false)

  const list = useResource((signal) => getJourneys(signal), [])
  const journeys = list.data?.journeys ?? []
  const asked = Number(params.get('journey'))
  const journey = journeys.find((j) => j.id === asked) ?? journeys[0]

  const funnel = useResource(
    (signal) => (journey ? getJourneyFunnel(journey.id, resolveWindow(), signal) : Promise.resolve(null)),
    [journey?.id, range.id, env],
    refresh.ms,
  )

  const pick = (id: number) =>
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        next.set('journey', String(id))
        return next
      },
      { replace: true },
    )

  async function remove(j: Journey) {
    const sure = await confirm({
      title: t('journeys.delete.title', { name: j.name }),
      body: t('journeys.delete.body'),
      confirmLabel: t('journeys.delete'),
      tone: 'danger',
    })
    if (!sure) return
    try {
      await deleteJourney(j.id)
      list.reload()
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('journeys.error'))
    }
  }

  return (
    <>
      <PageHeader
        title={t('journeys.title')}
        meta={<span>{range.label.toLowerCase()}</span>}
        actions={
          <>
            {journeys.length > 1 && journey && (
              <SelectField
                label={t('journeys.pick')}
                value={String(journey.id)}
                onChange={(value) => pick(Number(value))}
                options={journeys.map((j) => ({ value: String(j.id), label: j.name }))}
              />
            )}
            {can('services:write') && !creating && (
              <button type="button" className="button" onClick={() => setCreating(true)}>
                {t('journeys.new')}
              </button>
            )}
          </>
        }
      />

      {creating && (
        <JourneyForm
          onCancel={() => setCreating(false)}
          onSaved={(saved) => {
            setCreating(false)
            list.reload()
            pick(saved.id)
          }}
        />
      )}

      {list.loading && !list.data ? (
        <Panel>
          <Spinner label={t('journeys.loading')} />
        </Panel>
      ) : list.error ? (
        <Panel>
          <ErrorState error={list.error} onRetry={list.reload} />
        </Panel>
      ) : !journey ? (
        !creating && (
          <Panel>
            <EmptyState title={t('journeys.none')} hint={t('journeys.none.hint')} />
          </Panel>
        )
      ) : (
        <Panel
          title={journey.name}
          subtitle={t('journeys.window', { minutes: journey.window_minutes })}
          actions={
            can('services:write') && (
              <button type="button" className="button" onClick={() => void remove(journey)}>
                {t('journeys.delete')}
              </button>
            )
          }
        >
          {funnel.error ? (
            <ErrorState error={funnel.error} onRetry={funnel.reload} />
          ) : !funnel.data ? (
            <Spinner label={t('journeys.loading')} />
          ) : (
            <FunnelChart funnel={funnel.data} />
          )}
        </Panel>
      )}
    </>
  )
}

function FunnelChart({ funnel }: { funnel: Funnel }) {
  const t = useT()
  if (funnel.calls === 0) {
    return <EmptyState title={t('journeys.quiet')} hint={t('journeys.quiet.hint')} />
  }
  if (funnel.identified === 0) {
    return <EmptyState title={t('journeys.anonymous')} hint={t('journeys.anonymous.hint')} />
  }
  // The largest share lost between two steps is the one to open first.
  let worst = -1
  funnel.steps.forEach((step, i) => {
    if (i > 0 && (worst < 0 || step.conversion < funnel.steps[worst]!.conversion)) worst = i
  })

  return (
    <>
      <ol className="funnel">
        {funnel.steps.map((step, i) => (
          <li key={`${step.service}\u0000${step.transaction}\u0000${i}`} className={i === worst ? 'funnel-step is-worst' : 'funnel-step'}>
            {i > 0 && (
              <p className="funnel-drop">
                {t('journeys.drop', { share: formatPercent(1 - step.conversion) })}
              </p>
            )}
            <div className="funnel-row">
              <span className="funnel-index num" aria-hidden="true">
                {i + 1}
              </span>
              <div className="funnel-names">
                <code>{step.transaction}</code>
                <span className="cell-sub">{step.service}</span>
              </div>
              <div className="funnel-bar" aria-hidden="true">
                <i style={{ width: `${Math.max(step.overall * 100, step.users > 0 ? 1 : 0)}%` }} />
              </div>
              <span className="funnel-users num">{formatCount(step.users)}</span>
              <span className="funnel-share num cell-sub">{formatPercent(step.overall)}</span>
            </div>
          </li>
        ))}
      </ol>
      {funnel.identified < funnel.calls && (
        <p className="cell-sub funnel-coverage">
          {t('journeys.coverage', { identified: formatCount(funnel.identified), calls: formatCount(funnel.calls) })}
        </p>
      )}
    </>
  )
}

function JourneyForm({ onCancel, onSaved }: { onCancel: () => void; onSaved: (journey: Journey) => void }) {
  const t = useT()
  const toast = useToast()
  const resolveWindow = useWindowResolver()
  const { range, env } = useQueryState()
  const [name, setName] = useState('')
  const [windowMinutes, setWindowMinutes] = useState('30')
  const [steps, setSteps] = useState<string[]>(['', ''])
  const [busy, setBusy] = useState(false)

  // The steps are picked from the transactions the estate has, so a step
  // names a transaction the funnel can find rather than a guess at one.
  const txs = useResource((signal) => getTransactions({ ...resolveWindow(), limit: 500 }, signal), [range.id, env])
  const options = (txs.data?.transactions ?? []).map((tx) => ({
    value: `${tx.service}\u0000${tx.name}`,
    label: `${tx.service} · ${tx.name}`,
  }))
  const picked: JourneyStep[] = steps
    .filter(Boolean)
    .map((key) => {
      const [service = '', transaction = ''] = key.split('\u0000')
      return { service, transaction }
    })
  const ready = name.trim() !== '' && picked.length >= 2 && picked.length === steps.length

  async function save(event: FormEvent) {
    event.preventDefault()
    if (!ready) return
    setBusy(true)
    try {
      const saved = await createJourney({ name: name.trim(), window_minutes: Number(windowMinutes), steps: picked })
      toast.ok(t('journeys.saved', { name: saved.name }))
      onSaved(saved)
    } catch (failure) {
      toast.error(failure instanceof ApiError ? failure.message : t('journeys.error'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel title={t('journeys.new')} subtitle={t('journeys.new.hint')}>
      <form className="journey-form" onSubmit={(event) => void save(event)}>
        <div className="journey-form-head">
          <input
            type="text"
            required
            maxLength={200}
            value={name}
            placeholder={t('journeys.name.placeholder')}
            aria-label={t('journeys.name')}
            onChange={(event) => setName(event.target.value)}
          />
          <SelectField
            label={t('journeys.within')}
            value={windowMinutes}
            onChange={setWindowMinutes}
            options={WINDOWS.map((m) => ({ value: String(m), label: t('journeys.minutes', { count: m }) }))}
          />
        </div>
        <ol className="journey-form-steps">
          {steps.map((key, i) => (
            <li key={i}>
              <SelectField
                label={t('journeys.step', { n: i + 1 })}
                value={key}
                onChange={(value) => setSteps((all) => all.map((s, j) => (j === i ? value : s)))}
                options={[{ value: '', label: t('journeys.step.pick') }, ...options]}
                wide
              />
              {steps.length > 2 && (
                <button
                  type="button"
                  className="button"
                  aria-label={t('journeys.step.remove', { n: i + 1 })}
                  onClick={() => setSteps((all) => all.filter((_, j) => j !== i))}
                >
                  ×
                </button>
              )}
            </li>
          ))}
        </ol>
        <div className="journey-form-actions">
          {steps.length < 10 && (
            <button type="button" className="button" onClick={() => setSteps((all) => [...all, ''])}>
              {t('journeys.step.add')}
            </button>
          )}
          <button type="button" className="button" onClick={onCancel}>
            {t('common.cancel')}
          </button>
          <button type="submit" className="button button-primary" disabled={busy || !ready}>
            {t('journeys.save')}
          </button>
        </div>
      </form>
    </Panel>
  )
}
