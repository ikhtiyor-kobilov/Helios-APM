import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'

import {
  ApiError,
  createAlertRule,
  deleteAlertRule,
  getAlertRules,
  getChannels,
  updateAlertRule,
} from '../../lib/api'
import type { AlertMetric, AlertRule, AlertRuleInput, NotificationChannel, RuleKind, Severity } from '../../lib/api'
import './admin.css'

/*
 * Alert rules.
 *
 * The form asks for the four things a rule cannot be written without — what to
 * watch, when it counts as broken, how long it has to stay broken, and who
 * hears about it — and nothing else. Everything the evaluator supports beyond
 * that has a default that is right most of the time.
 *
 * `slo_burn` is deliberately absent from the kinds offered: the schema accepts
 * it, but `internal/slo` is phase 13 and the evaluator refuses it today. A
 * dropdown entry that always errors is worse than a missing feature.
 */

const KINDS: { value: RuleKind; label: string; hint: string }[] = [
  { value: 'threshold', label: 'Threshold', hint: 'a metric crosses a bound' },
  { value: 'baseline_deviation', label: 'Baseline deviation', hint: 'the metric leaves its learned band' },
  { value: 'heartbeat', label: 'Heartbeat', hint: 'a service that was reporting stops' },
]

const METRICS: AlertMetric[] = ['latency_p99', 'latency_p50', 'error_rate', 'rate']
const SEVERITIES: Severity[] = ['critical', 'warning', 'info']

/** The shape a new rule starts in: a p99 threshold on production, which is the
 *  rule almost everybody writes first. */
function blankRule(): AlertRuleInput {
  return {
    name: '',
    kind: 'threshold',
    service: '',
    environment: 'production',
    severity: 'warning',
    enabled: true,
    for_seconds: 300,
    escalate_after_seconds: 900,
    definition: { metric: 'latency_p99', comparator: '>', threshold: 1000, sigma: 3, stale_after_seconds: 300 },
    channel_ids: [],
    escalation_channel_ids: [],
  }
}

export function AlertRules() {
  const [rules, setRules] = useState<AlertRule[]>([])
  const [channels, setChannels] = useState<NotificationChannel[]>([])
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [draft, setDraft] = useState<AlertRuleInput>(blankRule)
  const [editing, setEditing] = useState<number | null>(null)

  const load = useCallback(async () => {
    try {
      const [ruleResponse, channelResponse] = await Promise.all([getAlertRules(), getChannels()])
      setRules(ruleResponse.rules ?? [])
      setChannels(channelResponse.channels ?? [])
      setError(null)
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The rules could not be read.')
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      if (editing === null) await createAlertRule(draft)
      else await updateAlertRule(editing, draft)
      setDraft(blankRule())
      setEditing(null)
      setError(null)
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The rule could not be saved.')
    } finally {
      setBusy(false)
    }
  }

  async function remove(rule: AlertRule) {
    try {
      await deleteAlertRule(rule.id)
      if (editing === rule.id) {
        setEditing(null)
        setDraft(blankRule())
      }
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The rule could not be deleted.')
    }
  }

  /** Editing loads the rule into the same form that creates one: two forms for
   *  one object is two places to fix the next time a field is added. */
  function edit(rule: AlertRule) {
    const { id: _id, ...rest } = rule
    setDraft(rest)
    setEditing(rule.id)
  }

  async function toggle(rule: AlertRule) {
    const { id: _id, ...rest } = rule
    try {
      await updateAlertRule(rule.id, { ...rest, enabled: !rule.enabled })
      await load()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The rule could not be changed.')
    }
  }

  const setDefinition = (patch: Partial<AlertRuleInput['definition']>) =>
    setDraft((current) => ({ ...current, definition: { ...current.definition, ...patch } }))

  return (
    <div className="admin-panel">
      <p className="admin-note">
        A rule fires when its condition holds for the whole `for` window. One
        scrape over the bound is a spike; five minutes over it is a problem.
      </p>

      {error && (
        <p className="admin-error" role="alert">
          {error}
        </p>
      )}

      <form className="admin-form admin-form-wide" onSubmit={(event) => void submit(event)}>
        <input
          required
          placeholder="name"
          aria-label="Rule name"
          value={draft.name}
          onChange={(event) => setDraft({ ...draft, name: event.target.value })}
        />
        <select
          aria-label="Rule kind"
          value={draft.kind}
          onChange={(event) => setDraft({ ...draft, kind: event.target.value as RuleKind })}
        >
          {KINDS.map((kind) => (
            <option key={kind.value} value={kind.value}>
              {kind.label} — {kind.hint}
            </option>
          ))}
        </select>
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

        {draft.kind !== 'heartbeat' && (
          <>
            <select
              aria-label="Metric"
              value={draft.definition.metric ?? 'latency_p99'}
              onChange={(event) => setDefinition({ metric: event.target.value as AlertMetric })}
            >
              {METRICS.map((metric) => (
                <option key={metric} value={metric}>
                  {metric}
                </option>
              ))}
            </select>
            {draft.kind === 'threshold' ? (
              <>
                <select
                  aria-label="Comparator"
                  value={draft.definition.comparator ?? '>'}
                  onChange={(event) => setDefinition({ comparator: event.target.value as '>' | '<' })}
                >
                  <option value=">">above</option>
                  <option value="<">below</option>
                </select>
                <input
                  type="number"
                  step="any"
                  aria-label="Threshold"
                  placeholder="threshold"
                  value={draft.definition.threshold ?? 0}
                  onChange={(event) => setDefinition({ threshold: Number(event.target.value) })}
                />
              </>
            ) : (
              <input
                type="number"
                step="0.1"
                aria-label="Sigma"
                placeholder="sigma"
                value={draft.definition.sigma ?? 3}
                onChange={(event) => setDefinition({ sigma: Number(event.target.value) })}
              />
            )}
          </>
        )}

        {draft.kind === 'heartbeat' && (
          <input
            type="number"
            aria-label="Stale after seconds"
            placeholder="stale after (s)"
            value={draft.definition.stale_after_seconds ?? 300}
            onChange={(event) => setDefinition({ stale_after_seconds: Number(event.target.value) })}
          />
        )}

        <select
          aria-label="Severity"
          value={draft.severity}
          onChange={(event) => setDraft({ ...draft, severity: event.target.value as Severity })}
        >
          {SEVERITIES.map((severity) => (
            <option key={severity} value={severity}>
              {severity}
            </option>
          ))}
        </select>
        <input
          type="number"
          aria-label="For seconds"
          placeholder="for (s)"
          value={draft.for_seconds}
          onChange={(event) => setDraft({ ...draft, for_seconds: Number(event.target.value) })}
        />
        <input
          type="number"
          aria-label="Escalate after seconds"
          placeholder="escalate after (s)"
          value={draft.escalate_after_seconds}
          onChange={(event) => setDraft({ ...draft, escalate_after_seconds: Number(event.target.value) })}
        />

        <fieldset className="admin-fieldset">
          <legend>Notify</legend>
          {channels.length === 0 ? (
            <p className="admin-empty">No channels yet. A rule with no channel fires into nothing.</p>
          ) : (
            channels.map((channel) => (
              <label key={channel.id} className="admin-check">
                <input
                  type="checkbox"
                  checked={draft.channel_ids.includes(channel.id)}
                  onChange={(event) =>
                    setDraft((current) => ({
                      ...current,
                      channel_ids: event.target.checked
                        ? [...current.channel_ids, channel.id]
                        : current.channel_ids.filter((id) => id !== channel.id),
                    }))
                  }
                />
                {channel.name} <span className="admin-faint">({channel.kind})</span>
              </label>
            ))
          )}
        </fieldset>

        <button className="button button-primary" type="submit" disabled={busy}>
          {busy ? 'Saving…' : editing === null ? 'Add rule' : 'Save rule'}
        </button>
        {editing !== null && (
          <button
            type="button"
            className="button"
            onClick={() => {
              setEditing(null)
              setDraft(blankRule())
            }}
          >
            Cancel
          </button>
        )}
      </form>

      {rules.length === 0 ? (
        <p className="admin-empty">No rules yet, so nothing can fire.</p>
      ) : (
        <table className="admin-table">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Kind</th>
              <th scope="col">Target</th>
              <th scope="col">Condition</th>
              <th scope="col">For</th>
              <th scope="col">Channels</th>
              <th scope="col">
                <span className="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rules.map((rule) => (
              <tr key={rule.id} className={rule.enabled ? undefined : 'admin-row-off'}>
                <td>{rule.name}</td>
                <td>{rule.kind}</td>
                <td>
                  {rule.service}
                  {rule.environment ? ` · ${rule.environment}` : ''}
                  {rule.operation ? ` · ${rule.operation}` : ''}
                </td>
                <td className="num">{describeCondition(rule)}</td>
                <td className="num">{rule.for_seconds}s</td>
                <td>{channelNames(rule.channel_ids, channels)}</td>
                <td className="admin-actions">
                  <button type="button" className="button" onClick={() => void toggle(rule)}>
                    {rule.enabled ? 'Disable' : 'Enable'}
                  </button>
                  <button type="button" className="button" onClick={() => edit(rule)}>
                    Edit
                  </button>
                  <button type="button" className="button" onClick={() => void remove(rule)}>
                    Delete
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}

/** The condition in the words the rule was written in, so the table can be read
 *  without opening each rule. */
export function describeCondition(rule: AlertRule): string {
  const { metric, comparator, threshold, sigma, stale_after_seconds } = rule.definition
  switch (rule.kind) {
    case 'threshold':
      return `${metric ?? 'value'} ${comparator ?? '>'} ${threshold ?? 0}`
    case 'baseline_deviation':
      return `${metric ?? 'value'} outside ${sigma ?? 3}σ`
    case 'heartbeat':
      return `no data for ${stale_after_seconds ?? 300}s`
    default:
      return 'phase 13'
  }
}

function channelNames(ids: number[], channels: NotificationChannel[]): string {
  if (ids.length === 0) return '—'
  return ids
    .map((id) => channels.find((channel) => channel.id === id)?.name ?? `#${id}`)
    .join(', ')
}
